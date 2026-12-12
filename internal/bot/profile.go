package bot

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"vibeq/internal/config"
	"vibeq/internal/gitx"
	"vibeq/internal/userstate"
)

const (
	GrokBuild = "grok-build"
	GrokBot   = "grok-bot"
	Local     = "local"
)

// Profiles live in the owner's settings directory. A repository provided
// by someone else cannot turn on a listener or grant itself permissions.
type Profile struct {
	Kind     string   `json:"kind"`
	Enabled  bool     `json:"enabled"`
	Branch   string   `json:"branch"`
	Delivery string   `json:"delivery"`
	Project  string   `json:"github_project,omitempty"`
	Mode     string   `json:"mode"`
	Allow    []string `json:"allow"`
	Port     int      `json:"port,omitempty"`
	Digest   string   `json:"digest,omitempty"`
	Version  string   `json:"version"`
	Identity string   `json:"identity"`
}

func ProfileName(kind string) string {
	switch kind {
	case GrokBuild:
		return "Grok Build"
	case GrokBot:
		return "Grok Bot"
	case Local:
		return "Local assistant"
	default:
		return ""
	}
}

func profileDir(repo string) (string, error) {
	return userstate.Dir(repo, "bots")
}

func ReadProfile(repo, kind string) (Profile, error) {
	if ProfileName(kind) == "" {
		return Profile{}, errors.New("unknown bot connection")
	}
	dir, err := profileDir(repo)
	if err != nil {
		return Profile{}, err
	}
	path := filepath.Join(dir, kind+".json")
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		p := Profile{Kind: kind, Delivery: "local", Mode: config.Vibes, Allow: []string{"submit", "reply"}}
		if kind == GrokBot {
			p.Port = 8214
		}
		return p, nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 16384 {
		return Profile{}, errors.New("check the private bot settings and file permissions")
	}
	raw, err := os.ReadFile(path)
	var p Profile
	if err != nil || json.Unmarshal(raw, &p) != nil || p.Kind != kind || p.Version == "" || p.Identity == "" {
		return Profile{}, errors.New("could not read this connection's settings")
	}
	return p, nil
}

func (p Profile) Address() string { return fmt.Sprintf("127.0.0.1:%d", p.Port) }

func (p Profile) options(repo string) Options {
	return Options{Repo: repo, Name: ProfileName(p.Kind), Branch: p.Branch, Delivery: p.Delivery, Mode: p.Mode, Allow: p.Allow,
		Connection: "managed/" + p.Kind + "/" + p.Identity, PerChat: p.Kind == GrokBot}
}

func (p Profile) hash() ([32]byte, error) {
	var h [32]byte
	b, err := hex.DecodeString(p.Digest)
	if err != nil || len(b) != len(h) {
		return h, errors.New("replace this connection's key")
	}
	copy(h[:], b)
	return h, nil
}

// SaveProfile issues a new secret only on first enable or explicit
// rotation. The returned secret is displayed once and never persisted.
func SaveProfile(repo string, p Profile, rotate bool) (Profile, string, error) {
	fail := func(err error) (Profile, string, error) { return Profile{}, "", err }
	if ProfileName(p.Kind) == "" {
		return fail(errors.New("choose a bot connection"))
	}
	dir, err := profileDir(repo)
	if err != nil {
		return fail(err)
	}
	lock, err := userstate.Lock(dir)
	if err != nil {
		return fail(err)
	}
	defer lock.Close()
	prev, err := ReadProfile(repo, p.Kind)
	if err != nil {
		return fail(err)
	}
	if p.Version != prev.Version {
		return fail(errors.New("this connection changed. Open it again to see the latest settings"))
	}
	p.Identity = prev.Identity
	if p.Identity == "" {
		p.Identity = rand.Text()
	}
	p.Version = rand.Text()
	p.Digest = ""
	reviewedProject := p.Project
	p.Project = ""
	secret := ""
	if p.Enabled {
		if p.Branch == "" {
			return fail(errors.New("choose a branch for the connection"))
		}
		s, err := Open(p.options(repo))
		if err != nil {
			return fail(err)
		}
		p.Project = s.project
		p.Delivery = s.opts.Delivery
		p.Mode = s.opts.Mode
		p.Allow = s.opts.Allow
		s.Close()
		if reviewedProject != "" && p.Project != reviewedProject {
			return fail(errors.New("the GitHub destination changed. Review it again"))
		}
		if p.Kind == GrokBot {
			if p.Port < 1024 || p.Port > 65535 {
				return fail(errors.New("choose a port from 1024 to 65535"))
			}
			p.Digest = prev.Digest
			if !prev.Enabled || rotate || p.Digest == "" {
				var b [32]byte
				if _, err := rand.Read(b[:]); err != nil {
					return fail(err)
				}
				secret = base64.RawURLEncoding.EncodeToString(b[:])
				digest := sha256.Sum256([]byte(secret))
				p.Digest = hex.EncodeToString(digest[:])
			}
			if _, err := p.hash(); err != nil {
				return fail(err)
			}
		}
	}
	if err := userstate.Write(dir, p.Kind+".json", p); err != nil {
		return fail(err)
	}
	return p, secret, nil
}

func OpenProfile(repo string, p Profile) (*Server, error) {
	if !p.Enabled || p.Version == "" || p.Branch == "" || p.Identity == "" {
		return nil, errors.New("enable this connection in /bots first")
	}
	s, err := Open(p.options(repo))
	if err != nil {
		return nil, err
	}
	if s.project != p.Project {
		s.Close()
		return nil, errors.New("the GitHub project changed. Review the connection in /bots")
	}
	s.active = func() bool {
		current, err := ReadProfile(repo, p.Kind)
		return err == nil && current.Enabled && current.Version == p.Version && current.Identity == p.Identity
	}
	if !s.active() {
		s.Close()
		return nil, errors.New("this connection changed. Reconnect to VibeQ")
	}
	return s, nil
}

// Check the configured project before showing publication permissions.
func GitHubProject(repo string) (string, error) {
	origin, err := gitx.GitHubOrigin(repo)
	if err != nil {
		return "", err
	}
	return origin.Project, nil
}
