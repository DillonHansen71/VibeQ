// Package tasklog shares recent command output between the worker and the TUI.
package tasklog

import (
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"vibeq/internal/paths"
)

const segmentSize = 1 << 20
const tailSize = 32 << 10

type Writer struct {
	mu   sync.Mutex
	path string
	file *os.File
	size int64
}

func filename(repo, id string) (string, error) {
	if !filepath.IsLocal(id) || filepath.Base(id) != id || id == "." {
		return "", fmt.Errorf("invalid task ID")
	}
	return filepath.Join(paths.Dir(repo), "output", id+".log"), nil
}

func Open(repo, id, step string) *Writer {
	w := &Writer{}
	path, err := filename(repo, id)
	if err == nil {
		err = os.MkdirAll(filepath.Dir(path), 0700)
	}
	if err == nil {
		w.path = path
		err = w.open()
	}
	if err != nil {
		log.Printf("task output: %v", err)
		return w
	}
	fmt.Fprintf(w, "\n── %s ──\n", strings.ReplaceAll(step, "_", " "))
	return w
}

func (w *Writer) open() error {
	f, err := os.OpenFile(w.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	w.file, w.size = f, info.Size()
	return nil
}

// The worker serializes phases. Within a phase stdout and stderr can arrive
// concurrently. Recording failures must not change the result of the command.
func (w *Writer) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := len(p)
	for w.file != nil && len(p) > 0 {
		if w.size >= segmentSize {
			w.file.Close()
			w.file = nil
			err := os.Rename(w.path, w.path+".1")
			if err == nil {
				err = w.open()
			}
			if err != nil {
				log.Printf("task output: %v", err)
				break
			}
		}
		count, err := w.file.Write(p[:min(int64(len(p)), segmentSize-w.size)])
		w.size += int64(count)
		if err != nil {
			log.Printf("task output: %v", err)
			w.file.Close()
			w.file = nil
			break
		}
		p = p[count:]
	}
	return n, nil
}

func (w *Writer) Close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.file != nil {
		w.file.Close()
		w.file = nil
	}
}

// Tail reads a bounded snapshot, including the previous segment after rotation.
func Tail(repo, id string) (string, error) {
	path, err := filename(repo, id)
	if err != nil {
		return "", err
	}
	last, err := readLast(path, tailSize)
	if err != nil {
		return "", err
	}
	if len(last) == tailSize {
		return string(last), nil
	}
	prev, err := readLast(path+".1", tailSize-len(last))
	return string(prev) + string(last), err
}

func readLast(path string, limit int) ([]byte, error) {
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	return io.ReadAll(io.NewSectionReader(f, max(0, info.Size()-int64(limit)), int64(limit)))
}
