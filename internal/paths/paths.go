// Package paths owns the on-disk layout of a vibeQ repo.
// State lives in <repo>/.vibeq so it is not part of the project tree.
package paths

import "path/filepath"

func Dir(repo string) string { return filepath.Join(repo, ".vibeq") }

func DB(repo string) string { return filepath.Join(Dir(repo), "vibeq.db") }

func Config(repo string) string { return filepath.Join(Dir(repo), "config.json") }

func Fault(repo string) string { return filepath.Join(Dir(repo), "fault") }

func Lock(repo string) string { return filepath.Join(Dir(repo), "worker.lock") }

func Log(repo string) string { return filepath.Join(Dir(repo), "worker.log") }

func Hooks(repo string) string { return filepath.Join(Dir(repo), "hooks") }

func Worktrees(repo string) string { return filepath.Join(Dir(repo), "worktrees") }

func Worktree(repo, name string) string { return filepath.Join(Worktrees(repo), name) }
