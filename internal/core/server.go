// Package core owns the plugin registry and all plugin processes on this host.
package core

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"aplaresearch/internal/link"
	"aplaresearch/internal/rpc"
	"aplaresearch/internal/store"
	"github.com/hashicorp/yamux"
)

type workspaceTask struct {
	path   string
	pinID  string
	cancel context.CancelFunc
}

type server struct {
	store    *store.Store
	mu       sync.Mutex
	running  map[string]int
	tasks    map[*workspaceTask]struct{}
	owner    string
	pool     map[*resident]struct{}
	exits    []link.ProcessInfo
	monitors sync.WaitGroup
}

func Serve(conn io.ReadWriteCloser, s *store.Store) error {
	session, err := yamux.Server(conn, nil)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	srv := &server{
		store: s.ForConnection(),
		owner: rand.Text(), pool: make(map[*resident]struct{}),
		running: make(map[string]int), tasks: make(map[*workspaceTask]struct{}),
	}
	var workers sync.WaitGroup
	workers.Go(func() { srv.reap(ctx) })
	defer func() { cancel(); session.Close(); workers.Wait(); srv.shutdown() }()
	for {
		stream, err := session.Accept()
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrClosedPipe) || errors.Is(err, yamux.ErrSessionShutdown) {
				return nil
			}
			return err
		}
		workers.Go(func() { srv.handle(ctx, stream) })
	}
}

func snapshot(s *store.Store) *link.Snapshot {
	ps, pluginErr := s.Plugins()
	current, recent, opened, workspaceErr := s.WorkspaceSnapshot()
	out := &link.Snapshot{
		Platform: store.Platform, Root: s.Root, Workspace: current, Recent: recent, OpenWorkspaces: opened, PageLeases: true,
	}
	if err := errors.Join(pluginErr, workspaceErr); err != nil {
		out.Warning = err.Error()
	}
	for _, p := range ps {
		enabled := p.Enabled
		out.Plugins = append(out.Plugins, link.Plugin{
			ID: p.ID, Name: p.Name, Description: p.Description, Protocol: p.Protocol, Icon: p.Icon,
			Executable: p.Executable, Version: p.Version, Enabled: enabled,
			SettingsPage: p.SettingsPage, Usage: p.Usage, UsageEn: p.UsageEn, Persistent: p.Persistent,
		})
		if enabled && p.Protocol == "theme" {
			if out.Themes == nil {
				out.Themes = make(map[string]link.Theme)
			}
			out.Themes[p.ID] = p.Colors
		}
		if enabled && p.Protocol == "jsonrpc" && p.Sidebar != nil {
			out.Sidebars = append(out.Sidebars, *p.Sidebar)
		}
	}
	return out
}

func (srv *server) handle(ctx context.Context, stream net.Conn) {
	defer stream.Close()
	stream.SetDeadline(time.Now().Add(15 * time.Second))
	var req link.Request
	if err := link.Read(stream, &req); err != nil {
		return
	}
	if err := srv.dispatch(ctx, stream, req); err != nil {
		_ = link.Write(stream, link.Reply{Error: err.Error()})
	}
}

func (srv *server) dispatch(ctx context.Context, stream net.Conn, req link.Request) error {
	if req.Version != link.Version {
		return fmt.Errorf("不兼容的内核协议版本 %d", req.Version)
	}
	if req.Op != link.ArchiveOp && (req.ArchiveVersion != "" || req.ArchiveSize != 0) {
		return errors.New("ZIP 上传参数不能用于普通请求")
	}
	s := srv.store
	var err error
	switch req.Op {
	case link.ArchiveOp:
		err = srv.receiveArchive(ctx, stream, req)
	case "list":
	case "workspace.browse":
		path, folders, err := s.Browse(req.Path)
		if err != nil {
			return fmt.Errorf("无法浏览文件夹: %w", err)
		}
		parent := filepath.Dir(path)
		if parent == path {
			parent = ""
		}
		result, err := json.Marshal(link.Directory{Path: path, Parent: parent, Folders: folders})
		if err != nil {
			return err
		}
		return link.Write(stream, link.Reply{Result: result})
	case "workspace.open", "workspace.forget":
		err = s.Workspace(req.Op, req.Path)
	case "workspace.close":
		err = srv.closeWorkspace(req.Path)
	case "uninstall":
		unlock, lockErr := srv.packageLock(ctx, req.ID)
		if lockErr != nil {
			return lockErr
		}
		err = s.Uninstall(req.ID)
		unlock()
	case "enable":
		err = srv.toggle(ctx, req.ID, req.Enabled)
	case "processes", "process.stop":
		return srv.processRequest(ctx, stream, req)
	case "call", "stream", "pin":
		return srv.execute(ctx, stream, req)
	default:
		return fmt.Errorf("不支持的操作 %q", req.Op)
	}
	if err != nil {
		return err
	}
	return link.Write(stream, link.Reply{Snapshot: snapshot(s)})
}

func (srv *server) closeWorkspace(path string) error {
	path, closing, err := srv.closeWorkspaceTasks(path)
	if err != nil || path == "" {
		return err
	}
	closeResidents(closing)
	srv.stopWorkers(path)
	return nil
}

func (srv *server) closeWorkspaceTasks(path string) (string, []*resident, error) {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	target := path
	if path == "" {
		current, _, err := srv.store.Workspaces()
		if err != nil {
			return "", nil, err
		}
		target = current
	}
	if err := srv.store.Workspace("workspace.close", path); err != nil || target == "" {
		return "", nil, err
	}
	path = target
	// The store accepts ~/ paths even when the directory has disappeared.
	if path[0] == '~' {
		path = filepath.Join(filepath.Dir(srv.store.Root), path[1:])
	}
	path = filepath.Clean(path)
	closing := srv.retire(func(r *resident) bool { return r.info.Workspace == path })
	for task := range srv.tasks {
		if task.path == path {
			task.cancel()
		}
	}
	return path, closing, nil
}

// The single reader handles both callback replies and FIN. A local yamux Close
// only sends FIN, so interrupt any outstanding read when the request ends.
func watchStream(parent context.Context, stream net.Conn, replies chan<- link.Reply) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(parent)
	go func() {
		defer cancel()
		for {
			var reply link.Reply
			if err := link.Read(stream, &reply); err != nil || replies == nil || reply.Callback != nil || reply.Snapshot != nil {
				return
			}
			select {
			case replies <- reply:
			case <-ctx.Done():
				return
			}
		}
	}()
	return ctx, func() {
		cancel()
		stream.SetReadDeadline(time.Now())
	}
}

var errRunning = store.ErrRunning

func (srv *server) packageLock(ctx context.Context, id string) (func(), error) {
	srv.mu.Lock()
	if err := ctx.Err(); err != nil {
		srv.mu.Unlock()
		return nil, err
	}
	if srv.running[id] != 0 {
		srv.mu.Unlock()
		return nil, errRunning
	}
	return srv.mu.Unlock, nil
}

func (srv *server) find(id string) (store.Plugin, error) {
	ps, err := srv.store.Plugins()
	for _, p := range ps {
		if p.ID == id {
			return p, nil
		}
	}
	if err != nil {
		return store.Plugin{}, err
	}
	return store.Plugin{}, fmt.Errorf("未找到插件 %s", id)
}

func (srv *server) execute(ctx context.Context, stream net.Conn, req link.Request) error {
	// Serialize validation and registration with close, never plugin I/O.
	// A blocked stdin copy cannot observe the client's FIN on its own.
	srv.mu.Lock()
	var workspace string
	var err error
	if req.Workspace == nil {
		workspace, _, err = srv.store.Workspaces()
	} else {
		workspace, err = srv.store.ResolveWorkspace(*req.Workspace)
	}
	if err != nil {
		srv.mu.Unlock()
		return err
	}
	var task *workspaceTask
	if req.Op == "pin" || workspace != "" && (req.Workspace != nil || req.Op == "call") {
		task = &workspaceTask{path: workspace}
		ctx, task.cancel = context.WithCancel(ctx)
		defer task.cancel()
		srv.tasks[task] = struct{}{}
	}
	// Pin the installation before checking authorization, until its process exits.
	srv.running[req.ID]++
	srv.mu.Unlock()
	defer func() {
		srv.mu.Lock()
		defer srv.mu.Unlock()
		delete(srv.tasks, task)
		srv.running[req.ID]--
		if srv.running[req.ID] == 0 {
			delete(srv.running, req.ID)
		}
	}()
	p, release, err := srv.store.Acquire(req.ID)
	if err != nil {
		return err
	}
	// The first persistent call hands its pin to the process monitor.
	defer func() {
		if release != nil {
			release()
		}
	}()
	if req.Op == "stream" {
		if p.Protocol != "stream" {
			return errors.New("该插件没有声明原始流接口")
		}
		return runStream(ctx, p, workspace, stream)
	}
	if p.Protocol != "jsonrpc" {
		return errors.New("该插件没有声明 JSON-RPC 接口")
	}
	if (req.Op == "pin" && p.Version != req.Path) || (req.PluginVersion != "" && p.Version != req.PluginVersion) {
		return errors.New("插件版本已变更，请重新打开页面")
	}
	if req.Op == "pin" {
		if p.Persistent {
			srv.mu.Lock()
			if !srv.store.Enabled(p.ID) {
				srv.mu.Unlock()
				return errors.New("插件已停用")
			}
			task.pinID = p.ID
			srv.mu.Unlock()
		}
		if err := link.Write(stream, link.Reply{}); err != nil {
			return err
		}
		stream.SetDeadline(time.Time{})
		stop := context.AfterFunc(ctx, func() { stream.SetReadDeadline(time.Now()) })
		defer stop()
		// No data is expected. FIN, workspace closure or disconnect releases the lock.
		var b [1]byte
		_, _ = stream.Read(b[:])
		return nil
	}
	var raw json.RawMessage
	if len(req.Params) == 0 {
		req.Params = json.RawMessage("{}")
	}
	var replies chan link.Reply
	var host func(context.Context, string, json.RawMessage) (json.RawMessage, error)
	if req.HostCalls {
		replies = make(chan link.Reply)
		host = func(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
			if strings.HasPrefix(method, "apla.storage.") {
				if !srv.store.Enabled(p.ID) {
					return nil, errors.New("插件已停用")
				}
				return pluginStorage(ctx, filepath.Join(srv.store.Root, "Config"), p.ID, workspace, method, params)
			}
			callback := &link.Request{Version: link.Version, Op: "host.call", ID: p.ID, Method: method, Params: params}
			stop := context.AfterFunc(ctx, func() { stream.SetWriteDeadline(time.Now()) })
			err := link.Write(stream, link.Reply{Callback: callback})
			stop()
			if err != nil {
				return nil, err
			}
			select {
			case reply := <-replies:
				if reply.Error != "" {
					return nil, errors.New(reply.Error)
				}
				return reply.Result, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
	}
	callCtx, cancel := watchStream(ctx, stream, replies)
	defer cancel()
	if p.Persistent {
		callCtx, timeout := context.WithTimeout(callCtx, 12*time.Second)
		defer timeout()
		proc, done, err := srv.borrow(callCtx, p, workspace, req.Method, &release)
		if err != nil {
			return err
		}
		defer done()
		if err := proc.Call(callCtx, req.Method, req.Params, &raw, host); err != nil {
			return err
		}
	} else if err := rpc.CallWithHost(callCtx, p.Executable, p.DataPath, p.LogPath, workspace, req.Method, req.Params, &raw, host); err != nil {
		return err
	}
	return link.Write(stream, link.Reply{Result: raw})
}

// After the acknowledgement both directions contain opaque bytes only.
func runStream(parent context.Context, p store.Plugin, workspace string, stream net.Conn) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	log, err := os.OpenFile(p.LogPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer log.Close()
	cmd := exec.CommandContext(ctx, p.Executable)
	cmd.Dir = p.DataPath
	cmd.Env = []string{}
	if workspace != "" {
		cmd.Env = append(cmd.Env, "APLA_WORKSPACE="+workspace)
	}
	cmd.Stderr = log
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	defer stdin.Close()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	defer stdout.Close()
	if err = cmd.Start(); err != nil {
		return err
	}
	defer func() { cancel(); cmd.Wait() }()
	if link.Write(stream, link.Reply{}) != nil {
		return nil
	}
	stream.SetDeadline(time.Time{})
	stop := context.AfterFunc(ctx, func() { stream.SetDeadline(time.Now()); stdin.Close(); stdout.Close() })
	defer stop()
	go func() { io.Copy(stdin, stream); cancel() }()
	io.Copy(stream, stdout)
	stream.SetReadDeadline(time.Now())
	return nil
}
