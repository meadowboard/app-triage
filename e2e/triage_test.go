package e2e

import (
	"encoding/json"
	"hash/fnv"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// scopes are the scopes the admin grants: everything the manifest asks
// for.
var scopes = []string{"items:read", "items:propose", "items:write", "projects:read"}

func TestTriage(t *testing.T) {
	stack := Start(t)
	owner := stack.Owner

	// Similarity needs an embedding provider.
	embeddings := startEmbeddings(t)
	owner.Do(t, "PUT", "/v1/model-providers/embeddings", map[string]any{
		"kind": "openai_compatible", "base_url": embeddings + "/v1", "model": "e2e-words", "api_key": nil,
	}, nil, http.StatusOK)

	// Install the app the way an admin does: start it without
	// credentials, install it from its manifest, then restart it with
	// what the install returned.
	bin := buildApp(t)
	listen := "127.0.0.1:" + freePort(t)
	base := stack.Expose(t, "http://"+listen)
	env := []string{"TRIAGE_LISTEN_ADDR=" + listen, "TRIAGE_BASE_URL=" + base}
	stop := runApp(t, bin, env)
	waitFor(t, 15*time.Second, "the app to serve its manifest", func() bool {
		resp, err := stack.HTTPClient().Get(base + "/manifest.json")
		if err != nil {
			return false
		}
		_ = resp.Body.Close()
		return resp.StatusCode == http.StatusOK
	})
	inst := stack.Install(t, base+"/manifest.json", scopes)
	stop()
	runApp(t, bin, append(env,
		"MEADOWBOARD_URL="+stack.URL+"/v1",
		"MEADOWBOARD_CLIENT_ID="+inst.OAuthClient.ClientID,
		"MEADOWBOARD_CLIENT_SECRET="+inst.OAuthClient.ClientSecret,
		"MEADOWBOARD_SIGNING_SECRET="+inst.WebhookSecret.Secret,
	))

	var app struct {
		Name          string   `json:"name"`
		GrantedScopes []string `json:"granted_scopes"`
	}
	owner.Do(t, "GET", "/v1/apps/"+inst.AppID, nil, &app, http.StatusOK)
	if !slices.Equal(slices.Sorted(slices.Values(app.GrantedScopes)), slices.Sorted(slices.Values(scopes))) {
		t.Fatalf("granted scopes = %v, want %v", app.GrantedScopes, scopes)
	}

	// A project whose Safari crashes are all labelled bug.
	project := newUUID()
	owner.Mutate(t, "createProject", map[string]any{"project_id": project, "key": "WEB", "name": "Web"})
	bug := newUUID()
	owner.Mutate(t, "createLabel", map[string]any{"label_id": bug, "project_id": project, "name": "bug", "color": "red"})
	original := createItem(t, owner, project, "Login page crashes on Safari", bug)
	createItem(t, owner, project, "Login page crashes on Safari 17", bug)
	createItem(t, owner, project, "Safari login page crashes", bug)
	createItem(t, owner, project, "Dark mode colours are wrong in settings", "")
	secret := newUUID()
	owner.Mutate(t, "createItem", map[string]any{"item_id": secret, "project_id": project,
		"title": "Login page crashes on Safari for the security team", "confidential": true})

	// The server embeds items in the background; wait until all four
	// public ones and the confidential one can be found.
	waitFor(t, 90*time.Second, "the items to be embedded", func() bool {
		var res struct {
			Results []json.RawMessage `json:"results"`
		}
		status, _ := owner.Try(t, "POST", "/v1/search/similar", map[string]any{"text": "Login page crashes on Safari", "project": project, "limit": 10, "min_score": 0}, &res)
		return status == http.StatusOK && len(res.Results) >= 5
	})

	// A new duplicate arrives: the server delivers item.created to the
	// app, and the app proposes the duplicate link and the label.
	dup := createItem(t, owner, project, "Login page crashes on Safari", "")
	var proposals []proposal
	waitFor(t, 60*time.Second, "the app's proposals", func() bool {
		proposals = listProposals(t, owner, dup)
		return len(proposals) >= 2
	})
	var linked, labelled bool
	for _, p := range proposals {
		if p.Proposer != inst.AppID {
			t.Errorf("proposal %s is by %s, want the app %s", p.ID, p.Proposer, inst.AppID)
		}
		switch p.Mutation.Name {
		case "linkItems":
			linked = p.Mutation.Args["kind"] == "duplicates" && p.Mutation.Args["target_item_id"] != secret
		case "addLabel":
			labelled = p.Mutation.Args["label_id"] == bug
		}
	}
	if !linked || !labelled {
		t.Fatalf("proposals = %+v, want a duplicates link and the bug label", proposals)
	}

	// A second delivery of the same event must not propose again.
	time.Sleep(3 * time.Second)
	if again := listProposals(t, owner, dup); len(again) != len(proposals) {
		t.Fatalf("%d proposals after waiting, want %d", len(again), len(proposals))
	}

	// The side panel lists the similar items, but never the confidential
	// one, which the app can't see.
	var panel struct {
		Tree json.RawMessage `json:"tree"`
	}
	owner.Do(t, "POST", "/v1/apps/"+inst.AppID+"/ui", map[string]any{"slot": "item_side_panel", "item_id": dup}, &panel, http.StatusOK)
	tree := string(panel.Tree)
	if !strings.Contains(tree, "Login page crashes on Safari 17") {
		t.Errorf("side panel doesn't list the similar items: %s", tree)
	}
	if strings.Contains(tree, "security team") || strings.Contains(tree, secret) {
		t.Errorf("side panel shows the confidential item: %s", tree)
	}
	owner.Do(t, "POST", "/v1/apps/"+inst.AppID+"/ui", map[string]any{"slot": "settings_page"}, &panel, http.StatusOK)

	// Agents and people reach the same triage through the app's tool.
	var tools struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	owner.Do(t, "GET", "/v1/app-tools", nil, &tools, http.StatusOK)
	if len(tools.Tools) != 1 || tools.Tools[0].Name != "triage__triage_item" {
		t.Fatalf("app tools = %+v", tools.Tools)
	}
	var result struct {
		IsError bool            `json:"isError"`
		Content json.RawMessage `json:"content"`
	}
	owner.Do(t, "POST", "/v1/app-tools/triage__triage_item", map[string]any{"arguments": map[string]any{"item_id": dup}}, &result, http.StatusOK)
	if result.IsError || !strings.Contains(string(result.Content), original) {
		t.Fatalf("triage_item = %+v, want the original as a duplicate", result)
	}
	if strings.Contains(string(result.Content), secret) {
		t.Fatalf("triage_item shows the confidential item: %s", result.Content)
	}

	// The tool has the caller's access, not the app's: it answers in a
	// private project the caller is in.
	private := newUUID()
	owner.Mutate(t, "createProject", map[string]any{"project_id": private, "key": "PRV", "name": "Private", "visibility": "private"})
	hidden := createItem(t, owner, private, "Quarterly numbers look wrong", "")
	waitFor(t, 60*time.Second, "the tool to answer in a private project", func() bool {
		owner.Do(t, "POST", "/v1/app-tools/triage__triage_item", map[string]any{"arguments": map[string]any{"item_id": hidden}}, &result, http.StatusOK)
		return !result.IsError && strings.Contains(string(result.Content), "Quarterly numbers look wrong")
	})
	owner.Do(t, "POST", "/v1/app-tools/triage__triage_item", map[string]any{"arguments": map[string]any{"item_id": secret}}, &result, http.StatusOK)
	if !result.IsError || strings.Contains(string(result.Content), "security team") {
		t.Fatalf("triage_item answers about the confidential item: %s", result.Content)
	}

	// A person approves the label proposal: the label is applied.
	for _, p := range proposals {
		if p.Mutation.Name == "addLabel" {
			owner.Mutate(t, "approveProposal", map[string]any{"proposal_id": p.ID})
		}
	}
	if d := getItem(t, owner, dup); !slices.Contains(d.Item.LabelIDs, bug) {
		t.Errorf("labels after approving = %v, want %s", d.Item.LabelIDs, bug)
	}

	// The panel's button marks the duplicate right away.
	owner.Do(t, "POST", "/v1/apps/"+inst.AppID+"/ui", map[string]any{"slot": "item_side_panel", "item_id": dup, "action": "dup-" + original}, &panel, http.StatusOK)
	d := getItem(t, owner, dup)
	if !slices.ContainsFunc(d.Links, func(l itemLink) bool {
		return l.Kind == "duplicates" && l.From == dup && l.To == original
	}) {
		t.Fatalf("links after marking the duplicate = %+v", d.Links)
	}
}

type itemLink struct {
	From string `json:"from_item_id"`
	To   string `json:"to_item_id"`
	Kind string `json:"kind"`
}

type itemDetail struct {
	Item struct {
		LabelIDs []string `json:"label_ids"`
	} `json:"item"`
	Links []itemLink `json:"links"`
}

func getItem(t *testing.T, s *Session, id string) itemDetail {
	t.Helper()
	var d itemDetail
	s.Do(t, "GET", "/v1/items/"+id, nil, &d, http.StatusOK)
	return d
}

type proposal struct {
	ID       string `json:"id"`
	Proposer string `json:"proposer_actor_id"`
	Status   string `json:"status"`
	Mutation struct {
		Name string         `json:"name"`
		Args map[string]any `json:"args"`
	} `json:"mutation"`
}

func listProposals(t *testing.T, s *Session, item string) []proposal {
	t.Helper()
	var res struct {
		Proposals []proposal `json:"proposals"`
	}
	s.Do(t, "GET", "/v1/proposals?item="+item, nil, &res, http.StatusOK)
	return res.Proposals
}

func createItem(t *testing.T, s *Session, project, title, label string) string {
	t.Helper()
	id := newUUID()
	args := map[string]any{"item_id": id, "project_id": project, "title": title}
	if label != "" {
		args["label_ids"] = []string{label}
	}
	s.Mutate(t, "createItem", args)
	return id
}

// buildApp builds the app's binary.
func buildApp(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "meadowboard-triage")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	cmd := exec.Command("go", "build", "-o", bin, "../cmd/meadowboard-triage") //nolint:gosec // a path in the test's temporary directory
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	return bin
}

// runApp starts the app and returns a function that stops it. It is also
// stopped when the test ends.
func runApp(t *testing.T, bin string, env []string) func() {
	t.Helper()
	cmd := exec.Command(bin)
	cmd.Env = append(os.Environ(), env...)
	logs := &strings.Builder{}
	cmd.Stdout, cmd.Stderr = logs, logs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	stopped := false
	stop := func() {
		if stopped {
			return
		}
		stopped = true
		_ = cmd.Process.Signal(os.Interrupt)
		_ = cmd.Wait()
	}
	t.Cleanup(func() {
		stop()
		if t.Failed() || os.Getenv("MEADOWBOARD_E2E_LOGS") != "" {
			t.Logf("app log:\n%s", logs.String())
		}
	})
	return stop
}

// startEmbeddings serves an OpenAI-style /v1/embeddings endpoint whose
// vectors count words, so texts that share words are similar.
func startEmbeddings(t *testing.T) string {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/embeddings", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input json.RawMessage `json:"input"`
			Model string          `json:"model"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var inputs []string
		if err := json.Unmarshal(req.Input, &inputs); err != nil {
			var one string
			if err := json.Unmarshal(req.Input, &one); err != nil {
				http.Error(w, "bad input", http.StatusBadRequest)
				return
			}
			inputs = []string{one}
		}
		type datum struct {
			Object    string    `json:"object"`
			Index     int       `json:"index"`
			Embedding []float64 `json:"embedding"`
		}
		out := struct {
			Object string  `json:"object"`
			Model  string  `json:"model"`
			Data   []datum `json:"data"`
		}{Object: "list", Model: req.Model}
		for i, in := range inputs {
			out.Data = append(out.Data, datum{Object: "embedding", Index: i, Embedding: wordVector(in)})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out)
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	addr := "127.0.0.1:" + freePort(t)
	srv.Addr = addr
	go func() { _ = srv.ListenAndServe() }()
	t.Cleanup(func() { _ = srv.Close() })
	return "http://" + addr
}

func wordVector(s string) []float64 {
	const dims = 256
	v := make([]float64, dims)
	for w := range strings.FieldsFuncSeq(strings.ToLower(s), func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9')
	}) {
		h := fnv.New32a()
		_, _ = h.Write([]byte(w))
		v[h.Sum32()%dims]++
	}
	var n float64
	for _, x := range v {
		n += x * x
	}
	if n == 0 {
		v[0] = 1
		return v
	}
	n = math.Sqrt(n)
	for i := range v {
		v[i] /= n
	}
	return v
}
