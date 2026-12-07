package catchup

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// FileCursor stores the position in a file in a directory the app owns.
// The file names the installation it belongs to, so a position from
// another server or installation is ignored rather than used.
type FileCursor struct {
	// Path is the file's path.
	Path string
	// APIURL and ClientID name the installation.
	APIURL, ClientID string
}

type cursorFile struct {
	APIURL   string `json:"api_url"`
	ClientID string `json:"client_id"`
	After    int64  `json:"after"`
}

// Load implements Cursor.
func (c *FileCursor) Load() (int64, bool, error) {
	b, err := os.ReadFile(c.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	var f cursorFile
	if err := json.Unmarshal(b, &f); err != nil {
		return 0, false, fmt.Errorf("catchup: %s: %w", c.Path, err)
	}
	if f.APIURL != c.APIURL || f.ClientID != c.ClientID || f.After < 0 {
		return 0, false, nil
	}
	return f.After, true, nil
}

// Save implements Cursor. It replaces the file atomically.
func (c *FileCursor) Save(seq int64) error {
	b, err := json.Marshal(cursorFile{APIURL: c.APIURL, ClientID: c.ClientID, After: seq})
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(c.Path), ".cursor-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), c.Path)
}
