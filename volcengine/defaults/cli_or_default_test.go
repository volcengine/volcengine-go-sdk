package defaults

import (
	"encoding/json"
	"fmt"
	"io/ioutil"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/volcengine/volcengine-go-sdk/volcengine/credentials/clicreds"
)

var cliOrDefaultEnvKeys = []string{
	"VOLCENGINE_PROFILE", "VOLCSTACK_PROFILE", "VOLCENGINE_DISABLE_DEFAULT_CREDENTIALS",
	"VOLCENGINE_CLI_CONFIG_FILE", "VOLCENGINE_LOGIN_CACHE_DIRECTORY",
	"VOLCENGINE_ACCESS_KEY", "VOLCENGINE_SECRET_KEY", "VOLCENGINE_SESSION_TOKEN",
	"VOLCSTACK_ACCESS_KEY", "VOLCSTACK_SECRET_KEY", "VOLCSTACK_SESSION_TOKEN",
	"VOLCSTACK_ACCESS_KEY_ID", "VOLCSTACK_SECRET_ACCESS_KEY",
	"VOLCENGINE_OIDC_TOKEN_FILE", "VOLCENGINE_OIDC_ROLE_TRN",
}

// isolateCliOrDefaultEnv clears every environment variable that affects the
// selection and restores the original values when the test finishes.
func isolateCliOrDefaultEnv(t *testing.T) {
	t.Helper()
	for _, key := range cliOrDefaultEnvKeys {
		old, ok := os.LookupEnv(key)
		os.Unsetenv(key)
		key := key
		t.Cleanup(func() {
			if ok {
				os.Setenv(key, old)
			} else {
				os.Unsetenv(key)
			}
		})
	}
}

func setEnv(t *testing.T, key, value string) {
	t.Helper()
	os.Setenv(key, value) // restored by isolateCliOrDefaultEnv
}

func akProfile(ak string) map[string]interface{} {
	return map[string]interface{}{"mode": "ak", "access-key": ak, "secret-key": "sk-" + ak, "region": "cn-beijing"}
}

func writeCliConfig(t *testing.T, cfg map[string]interface{}) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := ioutil.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func twoProfileConfig(t *testing.T, current string) string {
	return writeCliConfig(t, map[string]interface{}{
		"current": current,
		"profiles": map[string]interface{}{
			"cur": akProfile("AK_CUR"),
			"env": akProfile("AK_ENV"),
			"vs":  akProfile("AK_VS"),
		},
	})
}

func mustGetAK(t *testing.T, opts CliOrDefaultOptions) (string, *CredentialSelection) {
	t.Helper()
	creds, sel, err := NewCliOrDefaultCredentials(opts)
	if err != nil {
		t.Fatalf("NewCliOrDefaultCredentials: %v", err)
	}
	v, err := creds.Get()
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	return v.AccessKeyID, sel
}

func assertProfile(t *testing.T, sel *CredentialSelection, name, source string) {
	t.Helper()
	if sel.DefaultChain || sel.ProfileName != name || sel.Source != source || sel.CliProvider == nil {
		t.Fatalf("selection = %+v, want profile %q from %q", sel, name, source)
	}
}

func assertDefaultChain(t *testing.T, sel *CredentialSelection) {
	t.Helper()
	if !sel.DefaultChain || sel.ProfileName != "" || sel.Source != CredentialSourceDefaultChain || sel.CliProvider != nil {
		t.Fatalf("selection = %+v, want default chain", sel)
	}
}

func TestCliOrDefault_ExplicitProfileFound(t *testing.T) {
	isolateCliOrDefaultEnv(t)
	setEnv(t, "VOLCENGINE_PROFILE", "env")
	path := twoProfileConfig(t, "cur")

	ak, sel := mustGetAK(t, CliOrDefaultOptions{ConfigPath: path, Profile: "  vs "})
	assertProfile(t, sel, "vs", CredentialSourceExplicit)
	if ak != "AK_VS" {
		t.Fatalf("AK = %q, want AK_VS", ak)
	}
}

func TestCliOrDefault_ExplicitProfileNotFound(t *testing.T) {
	isolateCliOrDefaultEnv(t)
	path := twoProfileConfig(t, "cur")

	_, _, err := NewCliOrDefaultCredentials(CliOrDefaultOptions{ConfigPath: path, Profile: "missing"})
	if err == nil || err.Error() != `profile "missing" not found` {
		t.Fatalf("err = %v, want profile not found", err)
	}
	// 没有配置文件时显式 profile 同样不存在。
	_, _, err = NewCliOrDefaultCredentials(CliOrDefaultOptions{ConfigPath: filepath.Join(t.TempDir(), "none.json"), Profile: "cur"})
	if err == nil || err.Error() != `profile "cur" not found` {
		t.Fatalf("err = %v, want profile not found without config", err)
	}
}

func TestCliOrDefault_CurrentBeforeEnv(t *testing.T) {
	isolateCliOrDefaultEnv(t)
	setEnv(t, "VOLCENGINE_PROFILE", "env")
	setEnv(t, "VOLCSTACK_PROFILE", "vs")
	path := twoProfileConfig(t, "cur")

	// VOLCENGINE_PROFILE 指向另一个存在的 profile：current 优先，且 provider 不会再按 env 重新解析。
	ak, sel := mustGetAK(t, CliOrDefaultOptions{ConfigPath: path})
	assertProfile(t, sel, "cur", CredentialSourceCurrent)
	if ak != "AK_CUR" {
		t.Fatalf("AK = %q, want AK_CUR", ak)
	}
}

func TestCliOrDefault_EnvFallbackOrder(t *testing.T) {
	isolateCliOrDefaultEnv(t)
	path := twoProfileConfig(t, "")

	setEnv(t, "VOLCENGINE_PROFILE", "env")
	setEnv(t, "VOLCSTACK_PROFILE", "vs")
	ak, sel := mustGetAK(t, CliOrDefaultOptions{ConfigPath: path})
	assertProfile(t, sel, "env", CredentialSourceEnvVolcengine)
	if ak != "AK_ENV" {
		t.Fatalf("AK = %q, want AK_ENV", ak)
	}

	os.Unsetenv("VOLCENGINE_PROFILE")
	ak, sel = mustGetAK(t, CliOrDefaultOptions{ConfigPath: path})
	assertProfile(t, sel, "vs", CredentialSourceEnvVolcstack)
	if ak != "AK_VS" {
		t.Fatalf("AK = %q, want AK_VS", ak)
	}
}

func TestCliOrDefault_MissingSelectedProfileFallsBackToDefaultChain(t *testing.T) {
	isolateCliOrDefaultEnv(t)
	setEnv(t, "VOLCENGINE_ACCESS_KEY", "AK_FROM_ENV")
	setEnv(t, "VOLCENGINE_SECRET_KEY", "SK_FROM_ENV")

	// current 指向不存在的 profile：不报错，也不再看 env profile，直接走默认凭证链。
	setEnv(t, "VOLCENGINE_PROFILE", "env")
	ak, sel := mustGetAK(t, CliOrDefaultOptions{ConfigPath: twoProfileConfig(t, "gone")})
	assertDefaultChain(t, sel)
	if ak != "AK_FROM_ENV" {
		t.Fatalf("AK = %q, want AK_FROM_ENV", ak)
	}

	// env profile 指向不存在的 profile。
	setEnv(t, "VOLCENGINE_PROFILE", "gone")
	_, sel = mustGetAK(t, CliOrDefaultOptions{ConfigPath: twoProfileConfig(t, "")})
	assertDefaultChain(t, sel)
}

func TestCliOrDefault_SelectedProfileWinsOverEnvCredentials(t *testing.T) {
	isolateCliOrDefaultEnv(t)
	setEnv(t, "VOLCENGINE_ACCESS_KEY", "AK_FROM_ENV")
	setEnv(t, "VOLCENGINE_SECRET_KEY", "SK_FROM_ENV")

	ak, sel := mustGetAK(t, CliOrDefaultOptions{ConfigPath: twoProfileConfig(t, "cur")})
	assertProfile(t, sel, "cur", CredentialSourceCurrent)
	if ak != "AK_CUR" {
		t.Fatalf("AK = %q, want AK_CUR (env credentials must not override the profile)", ak)
	}
}

func TestCliOrDefault_DisableDefaultCredentials(t *testing.T) {
	isolateCliOrDefaultEnv(t)
	setEnv(t, "VOLCENGINE_ACCESS_KEY", "AK_FROM_ENV")
	setEnv(t, "VOLCENGINE_SECRET_KEY", "SK_FROM_ENV")
	setEnv(t, "VOLCENGINE_DISABLE_DEFAULT_CREDENTIALS", "true")

	creds, sel, err := NewCliOrDefaultCredentials(CliOrDefaultOptions{ConfigPath: twoProfileConfig(t, "")})
	if err == nil || creds != nil || !strings.Contains(err.Error(), "VOLCENGINE_DISABLE_DEFAULT_CREDENTIALS=true") {
		t.Fatalf("creds=%v err=%v, want disabled default chain error", creds, err)
	}
	assertDefaultChain(t, sel)

	// 选中 profile 时不受该开关影响。
	ak, _ := mustGetAK(t, CliOrDefaultOptions{ConfigPath: twoProfileConfig(t, "cur")})
	if ak != "AK_CUR" {
		t.Fatalf("AK = %q, want AK_CUR", ak)
	}

	// 只有精确的 "true" 才禁用。
	setEnv(t, "VOLCENGINE_DISABLE_DEFAULT_CREDENTIALS", "TRUE")
	if _, _, err := NewCliOrDefaultCredentials(CliOrDefaultOptions{ConfigPath: twoProfileConfig(t, "")}); err != nil {
		t.Fatalf("unexpected error for non-exact value: %v", err)
	}
}

func TestCliOrDefault_NoOrUnusableConfigFile(t *testing.T) {
	isolateCliOrDefaultEnv(t)
	setEnv(t, "VOLCENGINE_ACCESS_KEY", "AK_FROM_ENV")
	setEnv(t, "VOLCENGINE_SECRET_KEY", "SK_FROM_ENV")
	setEnv(t, "VOLCENGINE_PROFILE", "cur")
	dir := t.TempDir()

	cases := map[string]string{
		"missing":   filepath.Join(dir, "missing.json"),
		"empty":     filepath.Join(dir, "empty.json"),
		"malformed": filepath.Join(dir, "malformed.json"),
	}
	_ = ioutil.WriteFile(cases["empty"], nil, 0600)
	_ = ioutil.WriteFile(cases["malformed"], []byte(`{"current":"cur","profiles":{`), 0600)
	for name, path := range cases {
		ak, sel := mustGetAK(t, CliOrDefaultOptions{ConfigPath: path})
		assertDefaultChain(t, sel)
		if ak != "AK_FROM_ENV" || sel.ConfigPath != path {
			t.Fatalf("%s: AK=%q path=%q", name, ak, sel.ConfigPath)
		}
	}
}

func TestCliOrDefault_ConfigPathFromEnv(t *testing.T) {
	isolateCliOrDefaultEnv(t)
	path := twoProfileConfig(t, "cur")
	setEnv(t, "VOLCENGINE_CLI_CONFIG_FILE", path)

	ak, sel := mustGetAK(t, CliOrDefaultOptions{})
	assertProfile(t, sel, "cur", CredentialSourceCurrent)
	if ak != "AK_CUR" || sel.ConfigPath != path {
		t.Fatalf("AK=%q path=%q", ak, sel.ConfigPath)
	}
}

// 过期的 console-login cache：Persist 为 true 时写回，为 false 时只在内存中刷新。
func TestCliOrDefault_PersistControlsTokenCacheWriteBack(t *testing.T) {
	for _, persist := range []bool{false, true} {
		t.Run(fmt.Sprintf("persist=%v", persist), func(t *testing.T) {
			isolateCliOrDefaultEnv(t)
			var calls int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				atomic.AddInt32(&calls, 1)
				at, _ := json.Marshal(map[string]string{"access_key_id": "AK_REFRESHED", "secret_access_key": "S", "session_token": "T"})
				json.NewEncoder(w).Encode(map[string]interface{}{"access_token": string(at), "expires_in": 900})
			}))
			defer srv.Close()

			path := writeCliConfig(t, map[string]interface{}{
				"current":  "login",
				"profiles": map[string]interface{}{"login": map[string]interface{}{"mode": "console-login", "login-session": "s"}},
			})
			cacheDir := filepath.Join(filepath.Dir(path), "login", "cache")
			if err := os.MkdirAll(cacheDir, 0700); err != nil {
				t.Fatal(err)
			}
			cachePath := clicreds.LoginTokenCachePath(cacheDir, "s")
			cache := fmt.Sprintf(`{"login_session":"s","access_token":{"access_key_id":"AK_OLD","secret_access_key":"S","session_token":"T"},"refresh_token":"RT","client_id":"c","endpoint_url":%q,"issued_at":%q,"expires_in":900}`,
				srv.URL, time.Now().Add(-time.Hour).UTC().Format(time.RFC3339))
			if err := ioutil.WriteFile(cachePath, []byte(cache), 0600); err != nil {
				t.Fatal(err)
			}

			ak, sel := mustGetAK(t, CliOrDefaultOptions{ConfigPath: path, Persist: persist})
			assertProfile(t, sel, "login", CredentialSourceCurrent)
			if ak != "AK_REFRESHED" || atomic.LoadInt32(&calls) != 1 {
				t.Fatalf("AK=%q calls=%d", ak, calls)
			}
			if err := sel.CliProvider.LastPersistError(); err != nil {
				t.Fatalf("LastPersistError: %v", err)
			}
			data, err := ioutil.ReadFile(cachePath)
			if err != nil {
				t.Fatal(err)
			}
			if written := strings.Contains(string(data), "AK_REFRESHED"); written != persist {
				t.Fatalf("cache written=%v, want %v: %s", written, persist, data)
			}
		})
	}
}

// SelectionConfigPath：按该文件选择 profile，provider 仍按 ConfigPath（为空时
// VOLCENGINE_CLI_CONFIG_FILE / 默认路径）解析凭证。
func TestCliOrDefault_SelectionConfigPath(t *testing.T) {
	isolateCliOrDefaultEnv(t)
	selection := twoProfileConfig(t, "cur")
	providerFile := writeCliConfig(t, map[string]interface{}{
		"profiles": map[string]interface{}{"cur": akProfile("AK_PROVIDER_FILE")},
	})
	setEnv(t, "VOLCENGINE_CLI_CONFIG_FILE", providerFile)

	ak, sel := mustGetAK(t, CliOrDefaultOptions{SelectionConfigPath: selection})
	assertProfile(t, sel, "cur", CredentialSourceCurrent)
	if ak != "AK_PROVIDER_FILE" || sel.ConfigPath != selection {
		t.Fatalf("AK=%q selection path=%q", ak, sel.ConfigPath)
	}

	// 选择文件中不存在的 profile 不会因 provider 文件中存在而被选中。
	_, _, err := NewCliOrDefaultCredentials(CliOrDefaultOptions{SelectionConfigPath: providerFile, Profile: "env"})
	if err == nil || err.Error() != `profile "env" not found` {
		t.Fatalf("err = %v", err)
	}
}
