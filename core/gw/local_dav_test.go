package gw

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	stdpath "path"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vfs"
)

type localDAVMemDriver struct {
	id    string
	mu    sync.Mutex
	dirs  map[string]bool
	files map[string][]byte
}

func newLocalDAVMemDriver(id string) *localDAVMemDriver {
	return &localDAVMemDriver{
		id:    id,
		dirs:  map[string]bool{"/": true},
		files: make(map[string][]byte),
	}
}

func (d *localDAVMemDriver) AccountID() string  { return d.id }
func (d *localDAVMemDriver) DriverName() string { return "mock" }
func (d *localDAVMemDriver) List(_ context.Context, dirPath string) ([]driver.Entry, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	clean := stdpath.Clean("/" + strings.TrimPrefix(dirPath, "/"))
	if !d.dirs[clean] {
		return nil, errs.ErrNotFound
	}
	seen := make(map[string]bool)
	var out []driver.Entry
	prefix := clean
	if prefix != "/" {
		prefix += "/"
	}
	for dir := range d.dirs {
		if dir == clean || !strings.HasPrefix(dir, prefix) {
			continue
		}
		rest := strings.TrimPrefix(dir, prefix)
		if !strings.Contains(rest, "/") && !seen[rest] {
			seen[rest] = true
			out = append(out, driver.Entry{Name: rest, Path: dir, IsDir: true, ModTime: time.Now()})
		}
	}
	for fp, data := range d.files {
		if !strings.HasPrefix(fp, prefix) {
			continue
		}
		rest := strings.TrimPrefix(fp, prefix)
		if !strings.Contains(rest, "/") && !seen[rest] {
			seen[rest] = true
			out = append(out, driver.Entry{Name: rest, Path: fp, Size: int64(len(data)), ModTime: time.Now()})
		}
	}
	return out, nil
}
func (d *localDAVMemDriver) Stat(_ context.Context, relPath string) (driver.Entry, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	clean := stdpath.Clean("/" + strings.TrimPrefix(relPath, "/"))
	if d.dirs[clean] {
		return driver.Entry{Name: stdpath.Base(clean), Path: clean, IsDir: true, ModTime: time.Now()}, nil
	}
	if data, ok := d.files[clean]; ok {
		return driver.Entry{Name: stdpath.Base(clean), Path: clean, Size: int64(len(data)), ModTime: time.Now()}, nil
	}
	return driver.Entry{}, errs.ErrNotFound
}
func (d *localDAVMemDriver) ResolveLink(_ context.Context, relPath string, _ http.Header) (*driver.ResolvedLink, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	clean := stdpath.Clean("/" + strings.TrimPrefix(relPath, "/"))
	data, ok := d.files[clean]
	if !ok {
		return nil, errs.ErrNotFound
	}
	cp := append([]byte(nil), data...)
	return &driver.ResolvedLink{
		Policy:        driver.LinkMustProxy,
		ContentLength: int64(len(cp)),
		OpenRange: func(_ context.Context, start, length int64) (io.ReadCloser, error) {
			if start >= int64(len(cp)) {
				return io.NopCloser(bytes.NewReader(nil)), nil
			}
			end := int64(len(cp))
			if length > 0 && start+length < end {
				end = start + length
			}
			return io.NopCloser(bytes.NewReader(cp[start:end])), nil
		},
	}, nil
}
func (d *localDAVMemDriver) MakeDir(_ context.Context, parentPath, name string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.dirs[stdpath.Clean("/"+strings.TrimPrefix(stdpath.Join(parentPath, name), "/"))] = true
	return nil
}
func (d *localDAVMemDriver) Rename(_ context.Context, relPath, newName string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	oldP := stdpath.Clean("/" + strings.TrimPrefix(relPath, "/"))
	newP := stdpath.Clean(stdpath.Join(stdpath.Dir(oldP), newName))
	if data, ok := d.files[oldP]; ok {
		d.files[newP] = data
		delete(d.files, oldP)
		return nil
	}
	return errs.ErrNotFound
}
func (d *localDAVMemDriver) Move(_ context.Context, srcPath, dstDirPath string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	oldP := stdpath.Clean("/" + strings.TrimPrefix(srcPath, "/"))
	newP := stdpath.Clean(stdpath.Join(dstDirPath, stdpath.Base(oldP)))
	if data, ok := d.files[oldP]; ok {
		d.files[newP] = data
		delete(d.files, oldP)
		return nil
	}
	return errs.ErrNotFound
}
func (d *localDAVMemDriver) Remove(_ context.Context, relPath string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	clean := stdpath.Clean("/" + strings.TrimPrefix(relPath, "/"))
	if _, ok := d.files[clean]; ok {
		delete(d.files, clean)
		return nil
	}
	if d.dirs[clean] {
		delete(d.dirs, clean)
		return nil
	}
	return errs.ErrNotFound
}
func (d *localDAVMemDriver) Put(_ context.Context, dstDirPath, name string, r io.Reader, _ int64, _ time.Time) error {
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.files[stdpath.Clean("/"+strings.TrimPrefix(stdpath.Join(dstDirPath, name), "/"))] = data
	return nil
}
func (d *localDAVMemDriver) Quota(_ context.Context) (driver.QuotaInfo, error) {
	return driver.QuotaInfo{Total: 1 << 40, Used: 1024}, nil
}
func (d *localDAVMemDriver) Close(_ context.Context) error { return nil }

func pickFreeLocalPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

func TestLocalDAVLifecycleAuthAndCRUD(t *testing.T) {
	v := vfs.New(vfs.Config{StagingDir: t.TempDir()})
	rwDrv := newLocalDAVMemDriver("acc-rw")
	roDrv := newLocalDAVMemDriver("acc-ro")
	roDrv.files["/readonly.txt"] = []byte("immutable")

	if err := v.Mount(store.Mount{ID: "m-rw", VFSPath: "/rw", ReadOnly: false}, rwDrv); err != nil {
		t.Fatal(err)
	}
	if err := v.Mount(store.Mount{ID: "m-ro", VFSPath: "/ro", ReadOnly: true}, roDrv); err != nil {
		t.Fatal(err)
	}

	rootSrv, err := NewServer(Config{ListenAddr: "127.0.0.1:0", VFS: v})
	if err != nil {
		t.Fatal(err)
	}
	if err := rootSrv.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = rootSrv.Close(ctx)
	}()

	if _, err := rootSrv.EnableLocalDAV(context.Background(), 80, "rockpan", "1234567890"); err == nil {
		t.Fatal("expected error for privileged port 80")
	}
	if _, err := rootSrv.EnableLocalDAV(context.Background(), 8731, "rockpan", "short"); err == nil {
		t.Fatal("expected error for short credential")
	}

	port1 := pickFreeLocalPort(t)
	st, err := rootSrv.EnableLocalDAV(context.Background(), port1, "tester", "abcd1234efgh5678")
	if err != nil {
		t.Fatalf("EnableLocalDAV failed: %v", err)
	}
	if !st.Enabled || st.Port != port1 || st.DAVRootURL == "" {
		t.Fatalf("unexpected LocalDAVStatus: %+v", st)
	}

	cli := &http.Client{Timeout: 5 * time.Second}
	doReq := func(method, target string, body []byte, withAuth bool) *http.Response {
		t.Helper()
		var r io.Reader
		if body != nil {
			r = bytes.NewReader(body)
		}
		req, err := http.NewRequest(method, target, r)
		if err != nil {
			t.Fatal(err)
		}
		if method == "PROPFIND" {
			req.Header.Set("Depth", "1")
		}
		if withAuth {
			req.SetBasicAuth("tester", "abcd1234efgh5678")
		}
		resp, err := cli.Do(req)
		if err != nil {
			t.Fatalf("%s %s failed: %v", method, target, err)
		}
		return resp
	}

	resp := doReq("PROPFIND", st.DAVRootURL, nil, false)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without auth, got %d", resp.StatusCode)
	}

	resp = doReq("PROPFIND", st.DAVRootURL, nil, true)
	raw, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusMultiStatus {
		t.Fatalf("expected 207 PROPFIND, got %d: %s", resp.StatusCode, string(raw))
	}
	if !bytes.Contains(raw, []byte("rw")) || !bytes.Contains(raw, []byte("ro")) {
		t.Fatalf("expected rw and ro in PROPFIND body: %s", string(raw))
	}

	resp = doReq("MKCOL", st.DAVRootURL+"rw/notes", nil, true)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 MKCOL, got %d", resp.StatusCode)
	}
	resp = doReq("PUT", st.DAVRootURL+"rw/notes/hello.md", []byte("hello rockpan"), true)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusNoContent {
		t.Fatalf("expected 201/204 PUT, got %d", resp.StatusCode)
	}
	resp = doReq("GET", st.DAVRootURL+"rw/notes/hello.md", nil, true)
	gotBody, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(gotBody) != "hello rockpan" {
		t.Fatalf("unexpected GET result: status=%d body=%q", resp.StatusCode, string(gotBody))
	}
	mvReq, _ := http.NewRequest("MOVE", st.DAVRootURL+"rw/notes/hello.md", nil)
	mvReq.SetBasicAuth("tester", "abcd1234efgh5678")
	mvReq.Header.Set("Destination", st.DAVRootURL+"rw/notes/moved.md")
	mvReq.Header.Set("Overwrite", "T")
	resp, err = cli.Do(mvReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusNoContent {
		t.Fatalf("expected 201/204 MOVE, got %d", resp.StatusCode)
	}
	resp = doReq("DELETE", st.DAVRootURL+"rw/notes/moved.md", nil, true)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 204/200 DELETE, got %d", resp.StatusCode)
	}

	resp = doReq("PUT", st.DAVRootURL+"ro/bad.txt", []byte("blocked"), true)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 PUT on read-only mount, got %d", resp.StatusCode)
	}
	resp = doReq("DELETE", st.DAVRootURL+"ro/readonly.txt", nil, true)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 DELETE on read-only mount, got %d", resp.StatusCode)
	}

	port2 := pickFreeLocalPort(t)
	st2, err := rootSrv.EnableLocalDAV(context.Background(), port2, "tester", "abcd1234efgh5678")
	if err != nil {
		t.Fatalf("port swap failed: %v", err)
	}
	if st2.Port != port2 {
		t.Fatalf("expected swapped port %d, got %d", port2, st2.Port)
	}
	if err := rootSrv.Close(context.Background()); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if rootSrv.LocalDAVStatus().Enabled {
		t.Fatal("expected LocalDAV disabled after Server.Close")
	}
}
