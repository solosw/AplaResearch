package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"

	"github.com/solosw/AplaResearch/sdk"
)

// The core can dispatch consecutive requests to different processes. Small
// replies stay in memory. For long commands and large replies, the originating
// process owns the command and expires its private, short-lived result files.
const chunk = 480 << 10
const lease = 20 * time.Second

var validJob = regexp.MustCompile("^[A-Z2-7]{26}$")

type jobs struct {
	ctx     context.Context
	prefix  string
	running sync.WaitGroup
}

type ticket struct {
	ID     string `json:"id"`
	Offset int64  `json:"offset"`
}
type reply struct {
	ticket
	Done bool   `json:"done"`
	Part string `json:"part,omitempty"`
}

func newJobs(ctx context.Context, workspace string) *jobs {
	// The working directory is the SDK's private plugin data directory.
	scope := sha256.Sum256([]byte(os.Getenv("APLA_OWNER") + "\x00" + workspace))
	return &jobs{ctx: ctx, prefix: fmt.Sprintf("gitforge-%x-", scope[:16])}
}

func (j *jobs) start(run func(context.Context) (any, error)) (any, error) {
	ctx, cancel := context.WithTimeout(j.ctx, 5*time.Minute)
	type outcome struct {
		data []byte
		err  error
	}
	done := make(chan outcome, 1)
	j.running.Go(func() {
		value, err := run(ctx)
		var data []byte
		if err == nil {
			data, err = json.Marshal(value)
		}
		done <- outcome{data, err}
	})
	select {
	case result := <-done:
		if result.err != nil {
			cancel()
			return nil, failure(result.err.Error())
		}
		if len(result.data) <= chunk {
			cancel()
			return reply{Done: true, Part: base64.StdEncoding.EncodeToString(result.data)}, nil
		}
		done <- result
	case <-time.After(300 * time.Millisecond):
	}
	t := ticket{ID: rand.Text()}
	dir := j.prefix + t.ID
	if err := os.Mkdir(dir, 0700); err != nil {
		cancel()
		return nil, failure("无法建立 Git 任务，请刷新确认仓库状态")
	}
	j.running.Go(func() {
		defer cancel()
		defer os.RemoveAll(dir)
		tick := time.NewTicker(150 * time.Millisecond)
		defer tick.Stop()
		last := time.Now()
		for {
			select {
			case <-j.ctx.Done():
				return
			case <-tick.C:
				if _, err := os.Stat(filepath.Join(dir, "closed")); err == nil {
					return
				}
				if _, err := os.Stat(filepath.Join(dir, "cancel")); err == nil {
					cancel()
				}
				if st, err := os.Stat(filepath.Join(dir, "lease")); err == nil && st.ModTime().After(last) {
					last = st.ModTime()
				}
				if time.Since(last) > lease {
					return
				}
			case result := <-done:
				name := "result"
				if result.err != nil {
					name = "error"
					result.data = []byte(result.err.Error())
				}
				tmp := filepath.Join(dir, "pending")
				if os.WriteFile(tmp, result.data, 0600) != nil || os.Rename(tmp, filepath.Join(dir, name)) != nil {
					return
				}
			}
		}
	})
	return reply{ticket: t}, nil
}

func (j *jobs) lookup(raw json.RawMessage) (ticket, string, error) {
	var t ticket
	if json.Unmarshal(raw, &t) != nil || !validJob.MatchString(t.ID) || t.Offset < 0 || t.Offset%chunk != 0 {
		return t, "", failure("无效的 Git 任务")
	}
	dir := j.prefix + t.ID
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return t, "", failure("Git 任务已过期，请刷新确认仓库状态")
	}
	return t, dir, nil
}
func (j *jobs) result(_ *sdk.Host, raw json.RawMessage) (any, error) {
	t, dir, err := j.lookup(raw)
	if err != nil {
		return nil, err
	}
	mark := func(name string) error { return os.WriteFile(filepath.Join(dir, name), nil, 0600) }
	if mark("lease") != nil {
		return nil, failure("Git 任务已关闭")
	}
	for range 10 {
		if msg, err := os.ReadFile(filepath.Join(dir, "error")); err == nil {
			mark("closed")
			return nil, failure(string(msg))
		}
		file, err := os.Open(filepath.Join(dir, "result"))
		if err == nil {
			buf := make([]byte, chunk+1)
			n, err := file.ReadAt(buf, t.Offset)
			file.Close()
			if n == 0 || err != nil && err != io.EOF {
				return nil, failure("无法读取 Git 结果")
			}
			last := n <= chunk
			n = min(n, chunk)
			t.Offset += int64(n)
			if last {
				mark("closed")
			}
			return reply{ticket: t, Done: last, Part: base64.StdEncoding.EncodeToString(buf[:n])}, nil
		}
		if !os.IsNotExist(err) {
			return nil, failure("无法打开 Git 结果")
		}
		time.Sleep(30 * time.Millisecond)
	}
	return reply{ticket: t}, nil
}
func (j *jobs) cancel(_ *sdk.Host, raw json.RawMessage) (any, error) {
	_, dir, err := j.lookup(raw)
	if err != nil {
		return false, err
	}
	if os.WriteFile(filepath.Join(dir, "cancel"), nil, 0600) != nil {
		return false, failure("无法取消 Git 任务")
	}
	return true, nil
}
