package alerts

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"vibeq/internal/store"
	"vibeq/internal/userstate"
)

type Mode string

const (
	Off       Mode = "off"
	Decisions Mode = "decisions"
	All       Mode = "all"
)

func (m Mode) Label() string {
	switch m {
	case Decisions:
		return "Decisions only"
	case All:
		return "Decisions and completions"
	default:
		return "Off"
	}
}

type Settings struct {
	Mode     Mode                `json:"mode"`
	Version  string              `json:"version"`
	Cursor   int64               `json:"cursor"`
	Known    map[string][]string `json:"known,omitempty"`
	LastSent time.Time           `json:"last_sent"`
	RetryAt  time.Time           `json:"retry_at"`
	Issue    string              `json:"issue,omitempty"`
}

const fileName = "desktop.json"

func Read(repo string) (Settings, error) {
	dir, err := userstate.Dir(repo, "alerts")
	if err != nil {
		return Settings{}, err
	}
	return read(dir)
}

func read(dir string) (Settings, error) {
	path := filepath.Join(dir, fileName)
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return Settings{Mode: Off}, nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 16<<20 {
		return Settings{}, errors.New("check your private desktop alert settings")
	}
	var p Settings
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &p) != nil || p.Version == "" || p.Cursor < 0 || p.Mode != Off && p.Mode != Decisions && p.Mode != All {
		return Settings{}, errors.New("could not read the desktop alert settings")
	}
	return p, nil
}

func remember(d store.Decision) string {
	// The clock and discussion sequence can change on an identical retry.
	// Compare the actual action, requested version and displayed proposal.
	return store.Hash(strings.Join([]string{d.ParentID, d.SubtaskID, d.Kind, d.Action, d.ReviewURL, d.Candidate, d.TargetCommit, d.Message, d.Proposal}, "\x00"))
}

// Save records existing requests as a baseline. Enabling alerts on a busy
// project cannot immediately notify for historical work.
func Save(repo, version string, mode Mode) (Settings, error) {
	if mode != Off && mode != Decisions && mode != All {
		return Settings{}, errors.New("choose an alert setting")
	}
	dir, err := userstate.Dir(repo, "alerts")
	if err != nil {
		return Settings{}, err
	}
	lock, err := userstate.Lock(dir)
	if err != nil {
		return Settings{}, err
	}
	defer lock.Close()
	old, err := read(dir)
	if err != nil {
		return Settings{}, err
	}
	if old.Version != version {
		return Settings{}, errors.New("alert settings changed. Reopen /notify")
	}
	if old.Mode == mode {
		return old, nil
	}
	p := Settings{Mode: mode, Version: rand.Text()}
	if mode != Off {
		st, err := store.Open(repo)
		if err != nil {
			return Settings{}, err
		}
		defer st.Close()
		if p.Cursor, err = st.EventCursor(); err != nil {
			return Settings{}, err
		}
		snap, err := st.Snapshot()
		if err != nil {
			return Settings{}, err
		}
		p.Known = map[string][]string{}
		for _, d := range snap.Inbox() {
			p.Known[d.ParentID] = append(p.Known[d.ParentID], remember(d))
		}
	}
	if err := userstate.Write(dir, fileName, p); err != nil {
		return Settings{}, err
	}
	return p, nil
}
