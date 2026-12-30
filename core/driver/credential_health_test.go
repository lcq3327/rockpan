package driver_test

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
)

func buildTestJWT(expUnix int64) string {
	hdr := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none","typ":"JWT"}`))
	payload := base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf(`{"exp":%d}`, expUnix)))
	return hdr + "." + payload + ".sig"
}

func TestInspectCredentialHealthDrivers(t *testing.T) {
	now := time.Unix(1767000000, 0)
	day := int64(86400)

	t.Run("BaiduWebCookieFreshAndAged", func(t *testing.T) {
		raw, _ := json.Marshal(map[string]any{
			"auth_mode": "web_cookie",
			"bduss":     "abc1234567890",
		})
		fresh := driver.InspectCredentialHealth("BaiduNetdisk", raw, now.Unix()-5*day, now)
		if fresh.Health != driver.CredentialHealthHealthy || fresh.Mode != "web_cookie" {
			t.Fatalf("expected healthy web_cookie, got %+v", fresh)
		}
		aged := driver.InspectCredentialHealth("BaiduNetdisk", raw, now.Unix()-24*day, now)
		if aged.Health != driver.CredentialHealthExpiringSoon || aged.AgeDays != 24 || aged.RemainingDays != 6 {
			t.Fatalf("expected expiring_soon aged web_cookie, got %+v", aged)
		}
		if strings.Contains(aged.Warning, "abc1234567890") {
			t.Fatalf("warning leaked raw credential: %q", aged.Warning)
		}
	})

	t.Run("BaiduOAuthHealthy", func(t *testing.T) {
		raw, _ := json.Marshal(map[string]any{
			"refresh_token": "oauth_ref_123456",
		})
		rep := driver.InspectCredentialHealth("BaiduNetdisk", raw, now.Unix()-40*day, now)
		if rep.Health != driver.CredentialHealthHealthy || rep.Mode != "oauth_refresh" {
			t.Fatalf("expected healthy oauth_refresh, got %+v", rep)
		}
	})

	t.Run("QuarkMissingPuusAndAged", func(t *testing.T) {
		noPuus, _ := json.Marshal(map[string]any{"cookie": "other=val123456"})
		rep1 := driver.InspectCredentialHealth("Quark", noPuus, now.Unix()-day, now)
		if rep1.Health != driver.CredentialHealthExpiringSoon {
			t.Fatalf("expected expiring_soon when __puus missing, got %+v", rep1)
		}
		withPuus, _ := json.Marshal(map[string]any{"cookie": "__puus=super_val_99; foo=bar"})
		rep2 := driver.InspectCredentialHealth("UC", withPuus, now.Unix()-25*day, now)
		if rep2.Health != driver.CredentialHealthExpiringSoon || !strings.Contains(rep2.Warning, "UC") {
			t.Fatalf("expected UC expiring_soon, got %+v", rep2)
		}
		if strings.Contains(rep2.Warning, "super_val_99") {
			t.Fatalf("warning leaked raw cookie value: %q", rep2.Warning)
		}
	})

	t.Run("AliyunJWTExpiringAndExpired", func(t *testing.T) {
		soonJWT := buildTestJWT(now.Unix() + 3*day)
		rawSoon, _ := json.Marshal(map[string]any{"refresh_token": soonJWT})
		repSoon := driver.InspectCredentialHealth("AliyundriveOpen", rawSoon, now.Unix()-10*day, now)
		if repSoon.Health != driver.CredentialHealthExpiringSoon || repSoon.RemainingDays != 3 {
			t.Fatalf("expected expiring_soon in 3d, got %+v", repSoon)
		}
		if strings.Contains(repSoon.Warning, soonJWT) {
			t.Fatalf("warning leaked JWT: %q", repSoon.Warning)
		}

		expJWT := buildTestJWT(now.Unix() - 3600)
		rawExp, _ := json.Marshal(map[string]any{"refresh_token": expJWT})
		repExp := driver.InspectCredentialHealth("AliyundriveOpen", rawExp, now.Unix()-10*day, now)
		if repExp.Health != driver.CredentialHealthExpired {
			t.Fatalf("expected expired, got %+v", repExp)
		}
	})

	t.Run("WoPanAccessOnlyVsRefresh", func(t *testing.T) {
		accessOnly, _ := json.Marshal(map[string]any{"access_token": "wopan_at_1234567890"})
		rep1 := driver.InspectCredentialHealth("WoPan", accessOnly, now.Unix()-6*day, now)
		if rep1.Health != driver.CredentialHealthExpiringSoon {
			t.Fatalf("expected WoPan access-only aged warning, got %+v", rep1)
		}
		withRef, _ := json.Marshal(map[string]any{"refresh_token": "wopan_rt_1234567890"})
		rep2 := driver.InspectCredentialHealth("WoPan", withRef, now.Unix()-3*day, now)
		if rep2.Health != driver.CredentialHealthHealthy {
			t.Fatalf("expected WoPan fresh refresh healthy, got %+v", rep2)
		}
	})

	t.Run("Yun139MailCookiesVsAuth", func(t *testing.T) {
		mailCk, _ := json.Marshal(map[string]any{"mail_cookies": "rmkey=val123456"})
		rep1 := driver.InspectCredentialHealth("139Yun", mailCk, now.Unix()-11*day, now)
		if rep1.Health != driver.CredentialHealthExpiringSoon {
			t.Fatalf("expected 139Yun mail_cookies warning at 11d, got %+v", rep1)
		}
		authRaw, _ := json.Marshal(map[string]any{"authorization": "Basic dGVzdDoxMjM="})
		rep2 := driver.InspectCredentialHealth("139Yun", authRaw, now.Unix()-5*day, now)
		if rep2.Health != driver.CredentialHealthHealthy {
			t.Fatalf("expected 139Yun authorization healthy at 5d, got %+v", rep2)
		}
	})

	t.Run("InvalidJSON", func(t *testing.T) {
		rep := driver.InspectCredentialHealth("Quark", []byte("{bad"), now.Unix(), now)
		if rep.Health != driver.CredentialHealthExpired {
			t.Fatalf("expected expired for invalid JSON, got %+v", rep)
		}
	})
}
