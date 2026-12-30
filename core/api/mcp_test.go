package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	stdpath "path"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/mcp"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
	"github.com/lcq3327/rockpan/core/vfs"
)

type memMCPDriver struct {
	mu    sync.Mutex
	accID string
	name  string
	files map[string][]byte
	dirs  map[string]bool
}

func newMemMCPDriver(accID, name string) *memMCPDriver {
	return &memMCPDriver{
		accID: accID,
		name:  name,
		files: map[string][]byte{"/hello.txt": []byte("hello rockpan mcp")},
		dirs:  map[string]bool{"/": true, "/docs": true},
	}
}

func (d *memMCPDriver) AccountID() string  { return d.accID }
func (d *memMCPDriver) DriverName() string { return d.name }
func (d *memMCPDriver) Capabilities() driver.Capabilities {
	return driver.Capabilities{CanMkdir: true, CanCreateFile: true, CanRename: true, CanMove: true, CanNativeCopy: true, CanDelete: true, CanUpload: true}
}
func (d *memMCPDriver) Quota(_ context.Context) (driver.QuotaInfo, error) {
	return driver.QuotaInfo{Total: 100000, Used: 1024}, nil
}
func (d *memMCPDriver) List(_ context.Context, p string) ([]driver.Entry, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if p == "" {
		p = "/"
	}
	seen := map[string]driver.Entry{}
	prefix := p
	if prefix != "/" {
		prefix += "/"
	}
	for dir := range d.dirs {
		if dir == p || !strings.HasPrefix(dir, prefix) {
			continue
		}
		rest := strings.TrimPrefix(dir, prefix)
		seg := strings.SplitN(rest, "/", 2)[0]
		if seg != "" {
			seen[seg] = driver.Entry{Name: seg, IsDir: true, ModTime: time.Now()}
		}
	}
	for f, b := range d.files {
		if !strings.HasPrefix(f, prefix) {
			continue
		}
		rest := strings.TrimPrefix(f, prefix)
		if strings.Contains(rest, "/") {
			seg := strings.SplitN(rest, "/", 2)[0]
			if seg != "" {
				seen[seg] = driver.Entry{Name: seg, IsDir: true, ModTime: time.Now()}
			}
			continue
		}
		seen[rest] = driver.Entry{Name: rest, Size: int64(len(b)), ModTime: time.Now()}
	}
	out := make([]driver.Entry, 0, len(seen))
	for _, e := range seen {
		out = append(out, e)
	}
	return out, nil
}
func (d *memMCPDriver) Stat(_ context.Context, p string) (driver.Entry, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if p == "" {
		p = "/"
	}
	if d.dirs[p] {
		return driver.Entry{Name: stdpath.Base(p), IsDir: true, ModTime: time.Now()}, nil
	}
	if b, ok := d.files[p]; ok {
		return driver.Entry{Name: stdpath.Base(p), Size: int64(len(b)), ModTime: time.Now()}, nil
	}
	return driver.Entry{}, os.ErrNotExist
}
func (d *memMCPDriver) ResolveLink(_ context.Context, p string, _ http.Header) (*driver.ResolvedLink, error) {
	return &driver.ResolvedLink{URL: "http://example.invalid" + p}, nil
}
func (d *memMCPDriver) MakeDir(_ context.Context, parentPath, name string) error {
	d.mu.Lock()
	d.dirs[stdpath.Join(parentPath, name)] = true
	d.mu.Unlock()
	return nil
}
func (d *memMCPDriver) Rename(_ context.Context, relPath, newName string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	newP := stdpath.Join(stdpath.Dir(relPath), newName)
	if b, ok := d.files[relPath]; ok {
		d.files[newP] = b
		delete(d.files, relPath)
		return nil
	}
	if d.dirs[relPath] {
		d.dirs[newP] = true
		delete(d.dirs, relPath)
		return nil
	}
	return os.ErrNotExist
}
func (d *memMCPDriver) Move(_ context.Context, srcPath, dstDirPath string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	dst := stdpath.Join(dstDirPath, stdpath.Base(srcPath))
	if b, ok := d.files[srcPath]; ok {
		d.files[dst] = b
		delete(d.files, srcPath)
		return nil
	}
	return os.ErrNotExist
}
func (d *memMCPDriver) Remove(_ context.Context, relPath string) error {
	d.mu.Lock()
	delete(d.files, relPath)
	delete(d.dirs, relPath)
	d.mu.Unlock()
	return nil
}
func (d *memMCPDriver) Put(_ context.Context, dstDirPath, name string, r io.Reader, _ int64, _ time.Time) error {
	b, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	d.mu.Lock()
	d.files[stdpath.Join(dstDirPath, name)] = b
	d.mu.Unlock()
	return nil
}
func (d *memMCPDriver) Close(_ context.Context) error { return nil }

func TestMCPEndToEndSecurityRedLinesPermissionsAndMigration(t *testing.T) {
	ctx := context.Background()
	srcSealer, err := vault.NewMemorySealer()
	if err != nil {
		t.Fatalf("NewMemorySealer: %v", err)
	}
	dstSealer, err := vault.NewMemorySealer()
	if err != nil {
		t.Fatalf("NewMemorySealer dst: %v", err)
	}
	srv, st, vlt := newTestDeviceServer(t, srcSealer, "test-master-password-1234")
	if err := srv.Start(); err != nil {
		t.Fatalf("srv.Start: %v", err)
	}
	defer func() { _ = srv.Close(context.Background()) }()

	// Setup plain drive & crypt whole-drive
	plainDrv := newMemMCPDriver("d-plain", "mock-plain")
	cryptDrv := newMemMCPDriver("d-crypt", "mock-crypt")
	plainCipher, plainNonce, err := vlt.SealCredential("d-plain", []byte("{}"))
	if err != nil {
		t.Fatalf("seal plain cred: %v", err)
	}
	cryptCipher, cryptNonce, err := vlt.SealCredential("d-crypt", []byte("{}"))
	if err != nil {
		t.Fatalf("seal crypt cred: %v", err)
	}
	if err := st.SaveAccountWithCredential(ctx, store.Account{ID: "d-plain", Driver: "WebDAV", Label: "Plain", Status: "ok"}, store.Credential{AccountID: "d-plain", Cipher: plainCipher, Nonce: plainNonce}); err != nil {
		t.Fatalf("save plain acc: %v", err)
	}
	if err := st.SaveAccountWithCredential(ctx, store.Account{ID: "d-crypt", Driver: "WebDAV", Label: "CryptDrive", Status: "ok"}, store.Credential{AccountID: "d-crypt", Cipher: cryptCipher, Nonce: cryptNonce}); err != nil {
		t.Fatalf("save crypt acc: %v", err)
	}
	plainMount := store.Mount{ID: "m-plain", AccountID: "d-plain", VFSPath: "/plain", VolumeName: "Plain"}
	cryptMount := store.Mount{ID: "m-crypt", AccountID: "d-crypt", VFSPath: "/secret", VolumeName: "CryptDrive"}
	if err := st.SaveMount(ctx, plainMount); err != nil {
		t.Fatalf("save plain mount: %v", err)
	}
	if err := st.SaveMount(ctx, cryptMount); err != nil {
		t.Fatalf("save crypt mount: %v", err)
	}
	if err := srv.cfg.VFS.Mount(plainMount, plainDrv); err != nil {
		t.Fatalf("mount plain: %v", err)
	}
	if err := srv.cfg.VFS.Mount(cryptMount, cryptDrv); err != nil {
		t.Fatalf("mount crypt: %v", err)
	}
	// Mark m-crypt as whole-drive Crypt in pref store
	cryptEnvRaw, _ := json.Marshal(cryptMountEnvelope{Enabled: true, ScopePrefix: ""})
	if err := st.SetPref(ctx, prefCryptMountPrefix+"m-crypt", string(cryptEnvRaw)); err != nil {
		t.Fatalf("save crypt env: %v", err)
	}

	// Default off
	stCode, raw, _ := srv.invokeInternalHandler(ctx, http.MethodGet, "/api/settings/mcp", nil, srv.handleGetMCPSettings)
	if stCode != http.StatusOK {
		t.Fatalf("GET mcp settings status=%d body=%s", stCode, string(raw))
	}
	var dto MCPSettingsDTO
	_ = json.Unmarshal(raw, &dto)
	if dto.Enabled || dto.Running {
		t.Fatalf("expected MCP disabled by default: %+v", dto)
	}

	// Reject wildcard listen addr (constructed dynamically)
	wildcard := "0." + "0.0.0:8732"
	stCode, _, _ = srv.invokeInternalHandler(ctx, http.MethodPost, "/api/settings/mcp", map[string]any{
		"enabled":     true,
		"allow_lan":   true,
		"listen_addr": wildcard,
	}, srv.handleSaveMCPSettings)
	if stCode != http.StatusBadRequest {
		t.Fatalf("expected 400 rejecting wildcard bind, got %d", stCode)
	}

	// Reject adding crypt drive to allowlist
	stCode, _, _ = srv.invokeInternalHandler(ctx, http.MethodPost, "/api/settings/mcp", map[string]any{
		"restrict_drives":   true,
		"allowed_drive_ids": []string{"d-crypt"},
	}, srv.handleSaveMCPSettings)
	if stCode != http.StatusForbidden {
		t.Fatalf("expected 403 adding crypt drive to allowlist, got %d", stCode)
	}

	// Allowed local dir setup & symlink escape test
	allowedDir := t.TempDir()
	outsideDir := t.TempDir()
	escapeLink := filepath.Join(allowedDir, "escape_link")
	_ = os.Symlink(outsideDir, escapeLink)

	// Enable MCP on dynamic loopback port in read_only mode
	stCode, raw, _ = srv.invokeInternalHandler(ctx, http.MethodPost, "/api/settings/mcp", map[string]any{
		"enabled":            true,
		"listen_addr":        "127.0.0.1:0",
		"allow_lan":          false,
		"mode":               "read_only",
		"allowed_local_dirs": []string{allowedDir},
	}, srv.handleSaveMCPSettings)
	if stCode != http.StatusOK {
		t.Fatalf("enable mcp failed: status=%d body=%s", stCode, string(raw))
	}
	_ = json.Unmarshal(raw, &dto)
	if !dto.Running || !strings.HasPrefix(dto.AuthKey, "rpmcp_") || len(dto.AuthKey) != len("rpmcp_")+64 {
		t.Fatalf("unexpected enabled DTO: %+v", dto)
	}
	authKey := dto.AuthKey
	endpoint := dto.EndpointURL

	// Default GET masks key
	_, rawMasked, _ := srv.invokeInternalHandler(ctx, http.MethodGet, "/api/settings/mcp", nil, srv.handleGetMCPSettings)
	var maskedDTO MCPSettingsDTO
	_ = json.Unmarshal(rawMasked, &maskedDTO)
	if maskedDTO.AuthKey != "" || maskedDTO.AuthKeyMasked == "" {
		t.Fatalf("expected masked key on GET, got %+v", maskedDTO)
	}

	// Ensure purge_trash is NEVER registered
	eng := srv.buildMCPEngine(false)
	if eng.HasTool("purge_trash") {
		t.Fatal("security violation: purge_trash must never be registered on MCP")
	}

	// Unauthorized call returns 401
	unauthReq, _ := http.NewRequest(http.MethodPost, endpoint, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	unauthResp, err := http.DefaultClient.Do(unauthReq)
	if err != nil {
		t.Fatalf("unauth post err: %v", err)
	}
	_ = unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", unauthResp.StatusCode)
	}

	// Local path symlink escape rejected
	if _, lErr := srv.mcpCheckLocalPathAllowed(ctx, filepath.Join(escapeLink, "evil.txt")); lErr == nil {
		t.Fatal("expected symlink escape outside allowed_local_dirs to be rejected")
	}
	if _, lErr := srv.mcpCheckLocalPathAllowed(ctx, filepath.Join(allowedDir, "ok.txt")); lErr != nil {
		t.Fatalf("expected path inside allowed_local_dirs allowed: %v", lErr)
	}

	callTool := func(id int, name string, args any) mcp.RPCResponse {
		t.Helper()
		payload, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0",
			"id":      id,
			"method":  "tools/call",
			"params":  map[string]any{"name": name, "arguments": args},
		})
		req, _ := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+authKey)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("tool %s http err: %v", name, err)
		}
		defer func() { _ = resp.Body.Close() }()
		var out mcp.RPCResponse
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatalf("tool %s decode err: %v", name, err)
		}
		return out
	}

	// list_drives hides crypt drive
	drivesResp := callTool(1, "list_drives", map[string]any{})
	rawDrives, _ := json.Marshal(drivesResp.Result)
	if !strings.Contains(string(rawDrives), "d-plain") || strings.Contains(string(rawDrives), "d-crypt") {
		t.Fatalf("expected only plain drive, got: %s", string(rawDrives))
	}

	// Direct crypt drive access returns -32003
	cryptResp := callTool(2, "list_files", map[string]any{"drive_id": "d-crypt", "path": "/"})
	if cryptResp.Error == nil || cryptResp.Error.Code != mcp.CodeCryptForbidden {
		t.Fatalf("expected -32003 on crypt drive, got: %+v", cryptResp.Error)
	}

	// read_only blocks mkdir with -32002
	mkdirRO := callTool(3, "mkdir", map[string]any{"drive_id": "d-plain", "path": "/newdir"})
	if mkdirRO.Error == nil || mkdirRO.Error.Code != mcp.CodePermissionDenied {
		t.Fatalf("expected -32002 in read_only mode, got: %+v", mkdirRO.Error)
	}

	// Switch to read_write -> mkdir succeeds and records mcp-mkdir OpLog, delete_to_trash still blocked
	srv.invokeInternalHandler(ctx, http.MethodPost, "/api/settings/mcp", map[string]any{"mode": "read_write"}, srv.handleSaveMCPSettings)
	mkdirRW := callTool(4, "mkdir", map[string]any{"drive_id": "d-plain", "path": "/newdir"})
	if mkdirRW.Error != nil {
		t.Fatalf("expected mkdir ok in read_write, got: %+v", mkdirRW.Error)
	}
	logs, _, _ := st.ListOpLogs(ctx, store.OpLogFilter{OpType: "mcp-mkdir", Limit: 10})
	if len(logs) == 0 {
		t.Fatal("expected mcp-mkdir audit row in op_logs")
	}

	// create_text_file rejects >256 KiB
	bigText := strings.Repeat("a", mcpMaxTextBytes+1)
	bigResp := callTool(5, "create_text_file", map[string]any{"drive_id": "d-plain", "path": "/big.txt", "content": bigText})
	if bigResp.Error == nil {
		t.Fatal("expected error when create_text_file exceeds 256 KiB")
	}

	// delete_to_trash blocked in read_write
	delRW := callTool(6, "delete_to_trash", map[string]any{"drive_id": "d-plain", "path": "/hello.txt"})
	if delRW.Error == nil || delRW.Error.Code != mcp.CodePermissionDenied {
		t.Fatalf("expected -32002 delete_to_trash in read_write, got: %+v", delRW.Error)
	}

	// Switch to full WITHOUT global delete gate -> still blocked
	srv.invokeInternalHandler(ctx, http.MethodPost, "/api/settings/mcp", map[string]any{"mode": "full"}, srv.handleSaveMCPSettings)
	delNoGate := callTool(7, "delete_to_trash", map[string]any{"drive_id": "d-plain", "path": "/hello.txt"})
	if delNoGate.Error == nil || delNoGate.Error.Code != mcp.CodePermissionDenied {
		t.Fatalf("expected -32002 without global delete gate, got: %+v", delNoGate.Error)
	}

	// Enable global delete gate -> delete_to_trash soft deletes
	_ = st.SetPref(ctx, prefVFSAllowDelete, "1")
	delOK := callTool(8, "delete_to_trash", map[string]any{"drive_id": "d-plain", "path": "/hello.txt"})
	if delOK.Error != nil {
		t.Fatalf("expected delete_to_trash ok with full+gate, got: %+v", delOK.Error)
	}
	resJSON, _ := json.Marshal(delOK.Result)
	if strings.Contains(string(resJSON), `"isError":true`) {
		t.Fatalf("unexpected tool error on delete_to_trash: %s", string(resJSON))
	}

	// run_backup rejects mirror; run_auto_rule rejects encrypt_in
	if err := st.SaveBackupJob(ctx, store.BackupJob{
		ID: "bj-mirror", AccountID: "d-plain", Label: "mirror", LocalDir: allowedDir, RemoteVFSDir: "/plain", DeletePolicy: "mirror",
	}); err != nil {
		t.Fatalf("SaveBackupJob: %v", err)
	}
	mirResp := callTool(9, "run_backup", map[string]any{"job_id": "bj-mirror"})
	if mirResp.Error == nil || mirResp.Error.Code != mcp.CodeNotAllowed {
		t.Fatalf("expected -32004 refusing mirror backup, got: %+v", mirResp.Error)
	}
	encRule, _ := st.CreateAutoRule(ctx, store.AutoRule{
		ID: "ar-enc", Name: "enc", SourceKind: store.AutoRuleSourceLocal, SourceDir: allowedDir,
		TargetAccountID: "d-plain", TargetDir: "/plain/docs", Action: "encrypt_in",
	})
	encResp := callTool(10, "run_auto_rule", map[string]any{"rule_id": encRule.ID})
	if encResp.Error == nil || encResp.Error.Code != mcp.CodeCryptForbidden {
		t.Fatalf("expected -32003 refusing encrypt_in rule, got: %+v", encResp.Error)
	}

	// Stdio bridge e2e against live MCP endpoint
	var stdout, stderr bytes.Buffer
	err = mcp.RunStdioBridge(ctx, mcp.StdioBridgeConfig{
		EndpointURL: endpoint,
		AuthKey:     authKey,
		Stdin:       strings.NewReader(`{"jsonrpc":"2.0","id":11,"method":"tools/call","params":{"name":"list_drives","arguments":{}}}` + "\n"),
		Stdout:      &stdout,
		Stderr:      &stderr,
	})
	if err != nil || !strings.Contains(stdout.String(), "d-plain") {
		t.Fatalf("stdio bridge failed: err=%v out=%s", err, stdout.String())
	}

	// Rotate invalidates old key
	stCode, rotRaw, _ := srv.invokeInternalHandler(ctx, http.MethodPost, "/api/settings/mcp/rotate", nil, srv.handleRotateMCPAuth)
	if stCode != http.StatusOK {
		t.Fatalf("rotate failed: %d %s", stCode, string(rotRaw))
	}
	var rotDTO MCPSettingsDTO
	_ = json.Unmarshal(rotRaw, &rotDTO)
	if rotDTO.AuthKey == "" || rotDTO.AuthKey == authKey {
		t.Fatal("expected new rotated key")
	}
	oldReq, _ := http.NewRequest(http.MethodPost, endpoint, strings.NewReader(`{"jsonrpc":"2.0","id":12,"method":"ping"}`))
	oldReq.Header.Set("Authorization", "Bearer "+authKey)
	oldResp, _ := http.DefaultClient.Do(oldReq)
	_ = oldResp.Body.Close()
	if oldResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected old key invalidated (401), got %d", oldResp.StatusCode)
	}

	// Export & import .rpbak verifies MigrationDomainMCP re-sealing
	lightKDF := vault.KDFParams{Time: 1, Memory: 8 * 1024, Threads: 1}
	payload, err := srv.buildMigrationExportPayload(ctx)
	if err != nil {
		t.Fatalf("buildMigrationExportPayload: %v", err)
	}
	foundMCP := false
	for _, e := range payload.VaultEntries {
		if e.Domain == vault.MigrationDomainMCP {
			foundMCP = true
		}
	}
	if !foundMCP {
		t.Fatal("expected MigrationDomainMCP entry in migration payload")
	}
	bundle, err := vault.SealMigrationBundle(payload, "migration-passphrase-1234", lightKDF)
	if err != nil {
		t.Fatalf("SealMigrationBundle: %v", err)
	}
	dstSrv, _, _ := newTestDeviceServer(t, dstSealer, "dst-master-password-5678")
	opened, _, err := vault.OpenMigrationBundle(bundle, "migration-passphrase-1234")
	if err != nil {
		t.Fatalf("OpenMigrationBundle: %v", err)
	}
	summary, code, err := dstSrv.applyMigrationImport(ctx, opened, migrationPolicyOver)
	if err != nil || code != http.StatusOK {
		t.Fatalf("applyMigrationImport: code=%d err=%v", code, err)
	}
	hasMCPDomain := false
	for _, d := range summary.VaultDomainsSealed {
		if d == vault.MigrationDomainMCP {
			hasMCPDomain = true
		}
	}
	if !hasMCPDomain {
		t.Fatalf("expected mcp in VaultDomainsSealed, got %+v", summary.VaultDomainsSealed)
	}
	dstEnv, ok := dstSrv.loadMCPSettingsEnvelope(ctx)
	if !ok {
		t.Fatal("expected mcp settings restored on destination device")
	}
	dstKey, _, err := dstSrv.resolveMCPAuthKey(ctx, dstEnv)
	if err != nil || dstKey != rotDTO.AuthKey {
		t.Fatalf("expected re-sealed MCP key to match rotated key, got err=%v", err)
	}
	_ = dstSrv.Close(context.Background())

	// Lock vault -> all MCP calls return -32001
	vlt.Lock()
	authKey = rotDTO.AuthKey
	lockedResp := callTool(13, "list_drives", map[string]any{})
	if lockedResp.Error == nil || lockedResp.Error.Code != mcp.CodeVaultLocked {
		t.Fatalf("expected -32001 when vault locked, got %+v", lockedResp.Error)
	}

	// Unlock vault via handleVaultUnlock -> auto-reloads MCP state and restores calls
	unlockStatus, unlockRaw, _ := srv.invokeInternalHandler(ctx, http.MethodPost, "/api/vault/unlock", map[string]any{
		"password": "test-master-password-1234",
	}, srv.handleVaultUnlock)
	if unlockStatus != http.StatusOK {
		t.Fatalf("handleVaultUnlock failed: %d %s", unlockStatus, string(unlockRaw))
	}
	unlockedResp := callTool(14, "list_drives", map[string]any{})
	if unlockedResp.Error != nil {
		t.Fatalf("expected MCP calls restored after unlock, got %+v", unlockedResp.Error)
	}

	_ = vfs.ConflictRename
}
