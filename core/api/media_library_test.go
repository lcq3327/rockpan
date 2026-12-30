package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/driver/fakedriver"
	"github.com/lcq3327/rockpan/core/medialib"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
	"github.com/lcq3327/rockpan/core/vfs"
)

func TestMediaLibrarySourcesScanNFOMergeUpNextAndCryptIsolation(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(tmp, "rockpan.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	sealer, err := vault.NewMemorySealer()
	if err != nil {
		t.Fatal(err)
	}
	vl := vault.New(sealer)
	metaEnv, err := vl.InitNew("")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveVaultMeta(ctx, store.VaultMeta{
		HasMasterPwd: metaEnv.HasMasterPwd,
		WrappedDEK:   metaEnv.WrappedDEK,
		Nonce:        metaEnv.Nonce,
		Salt:         metaEnv.Salt,
	}); err != nil {
		t.Fatal(err)
	}

	mgr, err := driver.NewManager(driver.ManagerConfig{DataDir: tmp, TempDir: tmp, Store: st, Vault: vl})
	if err != nil {
		t.Fatal(err)
	}

	seedAccount := func(accID, label, vfsPath, mntID string, files map[string]string) {
		c, n, _ := vl.SealCredential(accID, []byte(`{"cookie":"lib_fixture"}`))
		if err := st.SaveAccountWithCredential(ctx, store.Account{
			ID: accID, Driver: "Quark", Label: label, PrimaryDriver: "Quark", Status: "ok",
		}, store.Credential{AccountID: accID, Cipher: c, Nonce: n}); err != nil {
			t.Fatal(err)
		}
		if err := st.SaveMount(ctx, store.Mount{ID: mntID, AccountID: accID, VFSPath: vfsPath, VolumeName: label, AutoMount: true}); err != nil {
			t.Fatal(err)
		}
		fd := fakedriver.New(accID, "Quark", nil)
		now := time.Now()
		ensureDir := func(dir string) {
			clean := filepath.ToSlash(dir)
			if clean == "/" || clean == "." {
				return
			}
			segs := strings.Split(strings.TrimPrefix(clean, "/"), "/")
			cur := "/"
			for _, seg := range segs {
				if seg == "" {
					continue
				}
				_ = fd.MakeDir(ctx, cur, seg)
				if cur == "/" {
					cur = "/" + seg
				} else {
					cur = cur + "/" + seg
				}
			}
		}
		for p, content := range files {
			dir := filepath.ToSlash(filepath.Dir(p))
			name := filepath.Base(p)
			ensureDir(dir)
			_ = fd.Put(ctx, dir, name, strings.NewReader(content), int64(len(content)), now)
		}
		mgr.RegisterCustomDriver(accID, fd)
	}

	seedAccount("d1", "网盘A", "/d1", "mnt-d1", map[string]string{
		"/剧集/庆余年/tvshow.nfo":                    `<tvshow><title>庆余年</title><rating>8.2</rating><plot>范闲的故事</plot><genre>古装</genre></tvshow>`,
		"/剧集/庆余年/poster.jpg":                    "img",
		"/剧集/庆余年/fanart.jpg":                    "bg",
		"/剧集/庆余年/Season 1/庆余年.S01E01.4K.HDR.mkv": "vid1",
		"/剧集/庆余年/Season 1/庆余年.S01E02.4K.mkv":     "vid2",
		"/电影/Dune.2024.2160p.DV.Atmos.mkv":      "dune",
		"/电影/Dune.2024.2160p.DV.Atmos.nfo":      `<movie><title>沙丘</title><year>2024</year><rating>8.8</rating></movie>`,
		"/加密区/secret.mp4":                       "sec",
	})
	seedAccount("d2", "网盘B", "/d2", "mnt-d2", map[string]string{
		"/追剧/庆余年/Season 2/庆余年.S02E01.1080p.mkv": "vid3",
	})

	// 将 /加密区 标记为局部 Crypt 加密目录（封存合法测试口令供 ActivateMount 包装）
	cp, cn, _ := vl.SealCredential("crypt:mnt-d1", []byte("vault-lib-pass"))
	cryptEnv, _ := json.Marshal(cryptMountEnvelope{
		Enabled:      true,
		EncryptNames: false,
		ScopePrefix:  "/加密区",
		SaltB64:      base64.RawStdEncoding.EncodeToString([]byte("0123456789abcdef")),
		CipherB64:    base64.RawStdEncoding.EncodeToString(cp),
		NonceB64:     base64.RawStdEncoding.EncodeToString(cn),
	})
	_ = st.SetPref(ctx, prefCryptMountPrefix+"mnt-d1", string(cryptEnv))

	v := vfs.New(vfs.Config{StagingDir: filepath.Join(tmp, "staging")})
	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Store:      st,
		Vault:      vl,
		DriverMgr:  mgr,
		VFS:        v,
		Platform:   newFakeMountPlatform(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = srv.Close(context.Background()) }()

	// 1. 加密目录禁止加入影视库
	rCrypt, _ := doAuthedJSONRequest(t, srv, http.MethodPost, "/api/media/library/sources", map[string]any{
		"drive_id": "d1",
		"path":     "/加密区",
	})
	if rCrypt.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 when adding crypt path to library, got %d", rCrypt.StatusCode)
	}

	// 2. 添加两个非加密目录并触发扫描
	rAdd1, rawAdd1 := doAuthedJSONRequest(t, srv, http.MethodPost, "/api/media/library/sources", map[string]any{
		"drive_id": "d1", "path": "/", "name": "网盘A全部",
	})
	if rAdd1.StatusCode != http.StatusOK {
		t.Fatalf("add d1 source failed: %d %s", rAdd1.StatusCode, string(rawAdd1))
	}
	var add1Resp struct {
		Source medialib.LibrarySource `json:"source"`
	}
	_ = json.Unmarshal(rawAdd1, &add1Resp)

	rAdd2, rawAdd2 := doAuthedJSONRequest(t, srv, http.MethodPost, "/api/media/library/sources", map[string]any{
		"drive_id": "d2", "path": "/追剧", "name": "网盘B追剧",
	})
	if rAdd2.StatusCode != http.StatusOK {
		t.Fatalf("add d2 source failed: %d %s", rAdd2.StatusCode, string(rawAdd2))
	}
	var add2Resp struct {
		Source medialib.LibrarySource `json:"source"`
	}
	_ = json.Unmarshal(rawAdd2, &add2Resp)

	rScan, rawScan := doAuthedJSONRequest(t, srv, http.MethodPost, "/api/media/library/scan", map[string]any{})
	if rScan.StatusCode != http.StatusOK {
		t.Fatalf("scan failed: %d %s", rScan.StatusCode, string(rawScan))
	}
	var lib struct {
		TotalMovies      int                             `json:"total_movies"`
		TotalSeries      int                             `json:"total_series"`
		TotalEpisodes    int                             `json:"total_episodes"`
		Movies           []medialib.LibraryItem          `json:"movies"`
		Series           []medialib.LibraryItem          `json:"series"`
		ContinueWatching []medialib.ContinueWatchingItem `json:"continue_watching"`
	}
	if err := json.Unmarshal(rawScan, &lib); err != nil {
		t.Fatalf("decode library: %v", err)
	}
	if lib.TotalMovies != 1 || lib.TotalSeries != 1 || lib.TotalEpisodes != 3 {
		t.Fatalf("unexpected counts (secret.mp4 must be excluded): %+v", lib)
	}
	if lib.Movies[0].Title != "沙丘" || lib.Movies[0].Year != 2024 || lib.Movies[0].Rating != 8.8 {
		t.Fatalf("movie NFO not applied: %+v", lib.Movies[0])
	}
	if lib.Series[0].Title != "庆余年" || lib.Series[0].Rating != 8.2 || len(lib.Series[0].Seasons) != 2 || len(lib.Series[0].DriveIDs) != 2 {
		t.Fatalf("series cross-drive merge / NFO failed: %+v", lib.Series[0])
	}
	if lib.Series[0].PosterPath == "" || lib.Series[0].BackdropPath == "" {
		t.Fatalf("expected series poster/backdrop matched: %+v", lib.Series[0])
	}

	// 3. 将 d1 的 S01E02 标记为已看完 -> 自动合成指向 d2 S02E01 的「下一集待看」卡片
	rProg, rawProg := doAuthedJSONRequest(t, srv, http.MethodPost, "/api/media/progress", map[string]any{
		"drive_id":     "d1",
		"path":         "/剧集/庆余年/Season 1/庆余年.S01E02.4K.mkv",
		"position_sec": 2690,
		"duration_sec": 2700,
	})
	if rProg.StatusCode != http.StatusOK {
		t.Fatalf("save progress failed: %d %s", rProg.StatusCode, string(rawProg))
	}
	rGet, rawGet := doAuthedTestRequest(t, srv, http.MethodGet, "/api/media/library")
	if rGet.StatusCode != http.StatusOK {
		t.Fatalf("get library failed: %d %s", rGet.StatusCode, string(rawGet))
	}
	lib.ContinueWatching = nil
	_ = json.Unmarshal(rawGet, &lib)
	if len(lib.ContinueWatching) != 1 || !lib.ContinueWatching[0].IsUpNext || lib.ContinueWatching[0].DriveID != "d2" || lib.ContinueWatching[0].EpisodeBadge != "S02E01" {
		t.Fatalf("expected cross-drive Up Next card pointing to d2 S02E01, got %+v", lib.ContinueWatching)
	}

	// 4. 删除 d2 目录源后确认校验通过
	rDel, _ := doAuthedTestRequest(t, srv, http.MethodDelete, "/api/media/library/sources/"+add2Resp.Source.ID)
	if rDel.StatusCode != http.StatusOK {
		t.Fatalf("delete source failed: %d", rDel.StatusCode)
	}
	_, rawAfter := doAuthedTestRequest(t, srv, http.MethodGet, "/api/media/library/sources")
	if strings.Contains(string(rawAfter), add2Resp.Source.ID) {
		t.Fatalf("expected deleted source removed: %s", string(rawAfter))
	}
	_ = add1Resp
}
