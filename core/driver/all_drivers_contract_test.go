package driver_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/OpenListTeam/OpenList/v4/rockpanfacade"
	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/driver/aliyundrive"
	"github.com/lcq3327/rockpan/core/driver/baidu"
	"github.com/lcq3327/rockpan/core/driver/cloud189"
	"github.com/lcq3327/rockpan/core/driver/gdrive"
	"github.com/lcq3327/rockpan/core/driver/onedrive"
	"github.com/lcq3327/rockpan/core/driver/pikpak"
	"github.com/lcq3327/rockpan/core/driver/quarkuc"
	"github.com/lcq3327/rockpan/core/driver/s3"
	"github.com/lcq3327/rockpan/core/driver/thunder"
	"github.com/lcq3327/rockpan/core/driver/webdav"
	"github.com/lcq3327/rockpan/core/driver/wopan"
	"github.com/lcq3327/rockpan/core/driver/yun139"
	"github.com/lcq3327/rockpan/core/errs"
)

type driverContractCase struct {
	name             string
	wantPolicy       driver.LinkPolicy
	wantFallbackDom  bool
	isCustomOnly     bool
	minimalRawJSON   string
	wantJSONFields   map[string]any
	wantRootID       string
	wantNonEmptyPath bool
}

func registerAllDrivers() {
	yun139.Register()
	wopan.Register()
	cloud189.Register()
	baidu.Register()
	gdrive.Register()
	quarkuc.Register()
	aliyundrive.Register()
	thunder.Register()
	webdav.Register()
	s3.Register()
	onedrive.Register()
	pikpak.Register()
}

func TestAllRegisteredDriversContract(t *testing.T) {
	registerAllDrivers()

	cases := []driverContractCase{
		{
			name:           yun139.DriverName,
			wantPolicy:     driver.LinkAuto,
			minimalRawJSON: `{"authorization":"Basic demo_auth_123456"}`,
			wantJSONFields: map[string]any{
				"type":             "personal_new",
				"client_type":      "pc",
				"report_real_size": true,
			},
		},
		{
			name:           wopan.DriverName,
			wantPolicy:     driver.LinkAuto,
			minimalRawJSON: `{"refresh_token":"demo_wo_refresh_1234","root_folder_id":"  "}`,
			wantJSONFields: map[string]any{
				"root_folder_id": "0",
			},
			wantRootID: "0",
		},
		{
			name:           cloud189.PrimaryDriverName,
			wantPolicy:     driver.LinkPreferProxy,
			minimalRawJSON: `{"username":"demo@example.com","password":"demo_value_1"}`,
			wantJSONFields: map[string]any{
				"no_use_ocr": true,
			},
		},
		{
			name:           cloud189.BackupDriverName,
			wantPolicy:     driver.LinkPreferProxy,
			minimalRawJSON: `{"username":"demo@example.com","password":"demo_value_1","root_folder_id":"  "}`,
			wantJSONFields: map[string]any{
				"root_folder_id": "-11",
			},
			wantRootID: "-11",
		},
		{
			name:           baidu.DriverName,
			wantPolicy:     driver.LinkPreferProxy,
			minimalRawJSON: `{"download_api":"crack","use_online_api":true,"refresh_token":"demo_bd_refresh","client_id":"demo_cid","client_secret":"demo_csec"}`,
			wantJSONFields: map[string]any{
				"download_api":     "official",
				"use_online_api":   false,
				"root_folder_path": "/",
			},
			wantNonEmptyPath: true,
		},
		{
			name:            gdrive.DriverName,
			wantPolicy:      driver.LinkMustProxy,
			wantFallbackDom: true,
			minimalRawJSON:  `{"use_online_api":true,"refresh_token":"demo_gd_refresh","client_id":"demo_cid","client_secret":"demo_csec","root_folder_id":"  "}`,
			wantJSONFields: map[string]any{
				"use_online_api": false,
				"root_folder_id": "root",
			},
			wantRootID: "root",
		},
		{
			name:           quarkuc.QuarkDriverName,
			wantPolicy:     driver.LinkMustProxy,
			minimalRawJSON: `{"cookie":"__pus=demo_session","root_folder_id":"  "}`,
			wantJSONFields: map[string]any{
				"root_folder_id": "0",
			},
			wantRootID: "0",
		},
		{
			name:           quarkuc.UCDriverName,
			wantPolicy:     driver.LinkMustProxy,
			minimalRawJSON: `{"cookie":"__pus=demo_session","root_folder_id":"  "}`,
			wantJSONFields: map[string]any{
				"root_folder_id": "0",
			},
			wantRootID: "0",
		},
		{
			name:           aliyundrive.DriverName,
			wantPolicy:     driver.LinkMustProxy,
			minimalRawJSON: `{"use_online_api":true,"refresh_token":"demo_ali_refresh","client_id":"demo_cid","client_secret":"demo_csec","root_folder_id":"  "}`,
			wantJSONFields: map[string]any{
				"use_online_api": false,
				"root_folder_id": "root",
			},
			wantRootID: "root",
		},
		{
			name:           thunder.DriverName,
			wantPolicy:     driver.LinkPreferProxy,
			minimalRawJSON: `{"username":"13800000000","password":"demo_value_1"}`,
		},
		{
			name:           thunder.ExpertDriverName,
			wantPolicy:     driver.LinkPreferProxy,
			minimalRawJSON: `{"refresh_token":"demo_th_refresh"}`,
		},
		{
			name:           webdav.DriverName,
			wantPolicy:     driver.LinkMustProxy,
			minimalRawJSON: `{"address":"https://dav.example.com/dav","username":"demo","password":"demo_value_1","tls_insecure_skip_verify":true,"root_folder_path":""}`,
			wantJSONFields: map[string]any{
				"tls_insecure_skip_verify": false,
				"root_folder_path":         "/",
			},
			wantNonEmptyPath: true,
		},
		{
			name:           s3.DriverName,
			wantPolicy:     driver.LinkMustProxy,
			isCustomOnly:   true,
			minimalRawJSON: `{"endpoint":"https://s3.example.com","bucket":"rockpan-test","access_key_id":"demo_ak","secret_access_key":"demo_sk","enable_direct_upload":true,"root_folder_path":""}`,
			wantJSONFields: map[string]any{
				"enable_direct_upload": false,
				"root_folder_path":     "/",
			},
		},
		{
			name:            onedrive.DriverName,
			wantPolicy:      driver.LinkMustProxy,
			wantFallbackDom: true,
			minimalRawJSON:  `{"use_online_api":true,"refresh_token":"demo_od_refresh","client_id":"demo_cid","client_secret":"demo_csec","root_folder_path":""}`,
			wantJSONFields: map[string]any{
				"use_online_api":   false,
				"root_folder_path": "/",
			},
			wantNonEmptyPath: true,
		},
		{
			name:            pikpak.DriverName,
			wantPolicy:      driver.LinkMustProxy,
			wantFallbackDom: true,
			minimalRawJSON:  `{"username":"demo@example.com","password":"demo_value_1","skip_verification":true}`,
			wantJSONFields: map[string]any{
				"skip_verification": false,
			},
		},
	}

	if len(cases) != 15 {
		t.Fatalf("期望覆盖全部 15 个驱动适配规范，实际=%d", len(cases))
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spec, ok := driver.LookupAdapter(tc.name)
			if !ok {
				t.Fatalf("LookupAdapter(%q) 未找到已注册规范", tc.name)
			}
			if spec.SanitizeAddition == nil {
				t.Fatalf("%s 缺少 SanitizeAddition", tc.name)
			}
			if spec.MapError == nil {
				t.Fatalf("%s 缺少 MapError", tc.name)
			}
			if spec.DefaultLinkPolicy != tc.wantPolicy {
				t.Fatalf("%s DefaultLinkPolicy 期望 %q，实际 %q", tc.name, tc.wantPolicy, spec.DefaultLinkPolicy)
			}
			if tc.wantFallbackDom && len(spec.FallbackDomains) == 0 {
				t.Fatalf("%s 必须声明代理兜底 FallbackDomains", tc.name)
			}
			if tc.isCustomOnly && spec.InstantiateCustom == nil {
				t.Fatalf("%s 定制驱动必须提供 InstantiateCustom", tc.name)
			}

			// 1. 非法 JSON 与空对象必须被拒绝为 ErrNeedRelogin。
			for _, bad := range []string{"{bad", "{}"} {
				if _, err := spec.SanitizeAddition(bad, false); !errors.Is(err, errs.ErrNeedRelogin) {
					t.Fatalf("%s 对输入 %q 应返回 ErrNeedRelogin，实际: %v", tc.name, bad, err)
				}
			}

			// 2. 合法最小凭据（附带待覆写危险字段）必须清洗成功并满足安全硬锁/默认根路径。
			cleanJSON, err := spec.SanitizeAddition(tc.minimalRawJSON, false)
			if err != nil {
				t.Fatalf("%s SanitizeAddition(minimal) 失败: %v", tc.name, err)
			}
			var parsed map[string]any
			if err := json.Unmarshal([]byte(cleanJSON), &parsed); err != nil {
				t.Fatalf("%s 解析清洗 JSON 失败: %v (raw=%s)", tc.name, err, cleanJSON)
			}
			for k, want := range tc.wantJSONFields {
				got, exists := parsed[k]
				if !exists {
					t.Fatalf("%s 清洗结果缺少预期字段 %q (raw=%s)", tc.name, k, cleanJSON)
				}
				if got != want {
					t.Fatalf("%s 字段 %q 期望 %#v，实际 %#v (raw=%s)", tc.name, k, want, got, cleanJSON)
				}
			}

			// 3. 上游封装驱动校验 NewUninitDriver 与 ResolveRootObj 根对象契约。
			if !tc.isCustomOnly {
				d, err := rockpanfacade.NewUninitDriver(tc.name, "acc-contract-"+tc.name, cleanJSON)
				if err != nil {
					t.Fatalf("%s NewUninitDriver 失败: %v", tc.name, err)
				}
				rootObj, err := rockpanfacade.ResolveRootObj(context.Background(), d)
				if err != nil {
					t.Fatalf("%s ResolveRootObj 失败: %v", tc.name, err)
				}
				if tc.wantRootID != "" && rootObj.GetID() != tc.wantRootID {
					t.Fatalf("%s 根对象 ID 期望 %q，实际 %q", tc.name, tc.wantRootID, rootObj.GetID())
				}
				if tc.wantNonEmptyPath && rootObj.GetPath() == "" {
					t.Fatalf("%s 根对象 Path 不应为空", tc.name)
				}
			}

			// 4. 错误映射契约：不 panic 且返回非空标准错误。
			notFoundErr := spec.MapError("stat", rockpanfacade.ErrObjectNotFound)
			if notFoundErr == nil {
				t.Fatalf("%s MapError(ErrObjectNotFound) 不应返回 nil", tc.name)
			}
			if !errors.Is(notFoundErr, errs.ErrNotFound) {
				t.Fatalf("%s MapError(ErrObjectNotFound) 期望归类为 ErrNotFound，实际: %v", tc.name, notFoundErr)
			}
			if deadlineErr := spec.MapError("list", context.DeadlineExceeded); deadlineErr == nil {
				t.Fatalf("%s MapError(DeadlineExceeded) 不应返回 nil", tc.name)
			}
		})
	}
}
