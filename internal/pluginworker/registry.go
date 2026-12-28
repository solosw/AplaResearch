package pluginworker

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Info is safe to return to the desktop. Never expose control secrets or
// addresses, command arguments, agent output or terminal input.
type Info struct {
	ID, Plugin, Workspace, Kind, Owner, State, ExitError string
	PID, ChildPID                                        int
	StartedAt, LastActive, ExitedAt                      time.Time
	RSSBytes, ChildRSSBytes                              uint64
	ChildExit                                            string
}

type record struct {
	Info
	Port   int
	Secret string
}

type command struct {
	ID, Secret, Owner string
	Stop              bool
}

var validID = regexp.MustCompile("^[A-Z2-7]{26}$")

const directory = ".workers"

func registry(dir string, create bool) (string, error) {
	path := filepath.Join(dir, directory)
	if create {
		if err := os.Mkdir(path, 0700); err != nil && !os.IsExist(err) {
			return "", err
		}
	}
	fi, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !fi.IsDir() {
		return "", errors.New("无效的插件会话目录")
	}
	return path, nil
}

func (r record) write(dir string) error {
	if !validID.MatchString(r.ID) {
		return errors.New("无效的插件会话标识")
	}
	path, err := registry(dir, true)
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(path, ".pending-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	err = json.NewEncoder(file).Encode(r)
	if err = errors.Join(err, file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), filepath.Join(path, r.ID+".json"))
}

func read(dir, id string) (record, error) {
	var r record
	if !validID.MatchString(id) {
		return r, errors.New("无效的插件会话标识")
	}
	path, err := registry(dir, false)
	if err != nil {
		return r, err
	}
	name := filepath.Join(path, id+".json")
	fi, err := os.Lstat(name)
	if err != nil {
		return r, err
	}
	if !fi.Mode().IsRegular() || fi.Size() > 64<<10 {
		return r, errors.New("无效的插件会话记录")
	}
	data, err := os.ReadFile(name)
	if err != nil {
		return r, err
	}
	if json.Unmarshal(data, &r) != nil || r.ID != id || r.ExitedAt.IsZero() && (!validID.MatchString(r.Secret) || r.Port < 1 || r.Port > 65535) {
		return r, errors.New("无效的插件会话记录")
	}
	return r, nil
}

func (r *record) finish(dir string, err error) error {
	r.Port, r.Secret = 0, ""
	r.State = "exited"
	if err != nil {
		r.State = "failed"
		r.ExitError = err.Error()
	}
	r.ExitedAt = time.Now()
	return r.write(dir)
}

func recordCrash(dir, id string, err error) {
	if r, e := read(dir, id); e == nil && r.ExitedAt.IsZero() {
		_ = r.finish(dir, err)
	}
}

func (r record) request(ctx context.Context, dir string, cmd command) (info Info, err error) {
	if !r.ExitedAt.IsZero() {
		return r.Info, nil
	}
	// An in-flight request may overlap a clean exit or another stop. Prefer
	// the worker's final record to a transport error in this case.
	defer func() {
		if err != nil {
			if final, e := read(dir, r.ID); e == nil && !final.ExitedAt.IsZero() {
				info, err = final.Info, nil
			}
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	conn, err := new(net.Dialer).DialContext(ctx, "tcp4", "127.0.0.1:"+strconv.Itoa(r.Port))
	if errors.Is(err, syscall.ECONNREFUSED) {
		// Re-read after a refused connection. A normal exit publishes its final
		// record before closing the listener. Never signal an unverified PID.
		current, e := read(dir, r.ID)
		if e != nil {
			return Info{}, e
		}
		if current.ExitedAt.IsZero() {
			e = current.finish(dir, errors.New("插件会话异常断开"))
		}
		return current.Info, e
	}
	if err != nil {
		return Info{}, err
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	conn.SetDeadline(deadline)
	cmd.ID, cmd.Secret = r.ID, r.Secret
	if err = json.NewEncoder(conn).Encode(cmd); err != nil {
		return Info{}, err
	}
	if err = json.NewDecoder(io.LimitReader(conn, 64<<10)).Decode(&info); err != nil {
		return Info{}, err
	}
	if info.ID != r.ID || info.PID != r.PID || info.Plugin != r.Plugin {
		return Info{}, errors.New("插件会话身份不匹配")
	}
	return info, nil
}

func records(dir string) ([]record, error) {
	path, err := registry(dir, false)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	files, err := os.ReadDir(path)
	if err != nil {
		return nil, err
	}
	var out []record
	var errs []error
	for _, f := range files {
		id, ok := strings.CutSuffix(f.Name(), ".json")
		if !ok || !validID.MatchString(id) {
			continue
		}
		r, err := read(dir, id)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		out = append(out, r)
	}
	return out, errors.Join(errs...)
}

// List reports live processes and a bounded history of recent exits.
func List(dir string) ([]Info, error) {
	all, err := records(dir)
	var live, exits []Info
	for _, r := range all {
		info, e := r.request(context.Background(), dir, command{})
		if e != nil {
			err = errors.Join(err, e)
			continue
		}
		if info.ExitedAt.IsZero() {
			info.RSSBytes = RSSBytes(info.PID)
			if info.ChildPID > 0 && info.ChildExit == "" {
				info.ChildRSSBytes = RSSBytes(info.ChildPID)
			}
			live = append(live, info)
		} else {
			exits = append(exits, info)
		}
	}
	slices.SortFunc(exits, func(a, b Info) int { return b.ExitedAt.Compare(a.ExitedAt) })
	for i, info := range exits {
		if i >= 20 || time.Since(info.ExitedAt) > 24*time.Hour {
			os.Remove(filepath.Join(dir, directory, info.ID+".json"))
			continue
		}
		live = append(live, info)
	}
	return live, err
}

// Stop waits for the worker to close its children and publish its exit record.
func Stop(ctx context.Context, dir, id string) error {
	return stop(ctx, dir, id, "")
}

// StopOwned requires the worker itself to verify the current connection. A
// stale process list cannot grant the previous connection permission to stop.
func StopOwned(ctx context.Context, dir, id, owner string) error {
	if owner == "" {
		return errors.New("缺少插件会话所有者")
	}
	return stop(ctx, dir, id, owner)
}

func stop(ctx context.Context, dir, id, owner string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	r, err := read(dir, id)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	info, err := r.request(ctx, dir, command{Stop: true, Owner: owner})
	if err != nil || !info.ExitedAt.IsZero() {
		return err
	}
	if owner != "" && info.Owner != owner {
		return errors.New("插件会话已由其他连接接管")
	}
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
			current, err := read(dir, id)
			if os.IsNotExist(err) {
				return nil
			}
			if err != nil || !current.ExitedAt.IsZero() {
				return err
			}
		}
	}
}

func StopAll(ctx context.Context, dir string) error { return stopMatching(ctx, dir, "", "") }

// StopOwner only closes native windows. Page workers can outlive a broken SSH
// connection and are renewed by their authenticated document after reconnect.
func StopOwner(ctx context.Context, dir, owner string) error {
	if owner == "" {
		return nil
	}
	return stopMatching(ctx, dir, owner, "")
}

// StopWorkspace checks live ownership again because page workers can change
// connections without rewriting their original on-disk registration.
func StopWorkspace(ctx context.Context, dir, owner, workspace string) error {
	if owner == "" || workspace == "" {
		return errors.New("缺少工作区或连接标识")
	}
	return stopMatching(ctx, dir, owner, workspace)
}

func stopMatching(ctx context.Context, dir, owner, workspace string) error {
	all, err := records(dir)
	var group sync.WaitGroup
	var mu sync.Mutex
	for _, r := range all {
		if !r.ExitedAt.IsZero() || workspace != "" && r.Workspace != workspace || workspace == "" && owner != "" && (r.Kind != "window" || r.Owner != owner) {
			continue
		}
		group.Go(func() {
			if workspace != "" {
				current, e := r.request(ctx, dir, command{})
				if e != nil || current.Owner != owner {
					return
				}
			}
			if e := stop(ctx, dir, r.ID, owner); e != nil {
				mu.Lock()
				err = errors.Join(err, e)
				mu.Unlock()
			}
		})
	}
	group.Wait()
	return err
}
