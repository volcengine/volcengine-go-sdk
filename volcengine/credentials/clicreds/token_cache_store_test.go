package clicreds

import (
	"context"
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

	"github.com/volcengine/volcengine-go-sdk/volcengine/credentials"
)

type fakeConsoleLoginOAuth struct {
	calls  int32
	before func() // 在返回响应前执行，用于模拟刷新期间其他进程的操作
}

func (f *fakeConsoleLoginOAuth) RefreshToken(ctx context.Context, req *ConsoleLoginRefreshTokenRequest) (*ConsoleLoginTokenResponse, error) {
	n := atomic.AddInt32(&f.calls, 1)
	if f.before != nil {
		f.before()
	}
	at, _ := json.Marshal(map[string]string{
		"access_key_id":     fmt.Sprintf("AK_NEW_%d", n),
		"secret_access_key": "SK_NEW",
		"session_token":     "TOKEN_NEW",
	})
	return &ConsoleLoginTokenResponse{AccessToken: string(at), ExpiresIn: 900, TokenType: "Bearer"}, nil
}

func newConsoleLoginOAuthServer(t *testing.T, calls *int32) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(calls, 1)
		at, _ := json.Marshal(map[string]string{"access_key_id": fmt.Sprintf("AK_SRV_%d", n), "secret_access_key": "S", "session_token": "T"})
		json.NewEncoder(w).Encode(map[string]interface{}{"access_token": string(at), "expires_in": 900})
	}))
}

// writeExpiredLoginCache 写入一个 access_token 已过期、带 refresh_token 和未知字段的 cache。
func writeExpiredLoginCache(t *testing.T, cacheDir, loginSession string) string {
	t.Helper()
	if err := os.MkdirAll(cacheDir, 0700); err != nil {
		t.Fatal(err)
	}
	path := LoginTokenCachePath(cacheDir, loginSession)
	data := fmt.Sprintf(`{
  "login_session": %q,
  "access_token": {"access_key_id": "AK_OLD", "secret_access_key": "SK_OLD", "session_token": "TOKEN_OLD"},
  "refresh_token": "RT0",
  "id_token": "IDT",
  "client_id": "client",
  "scope": "scope",
  "issued_at": %q,
  "expires_in": 900,
  "token_type": "Bearer",
  "x_unknown": {"n": 12345678901234567890}
}`, loginSession, time.Now().Add(-time.Hour).UTC().Format(time.RFC3339))
	if err := ioutil.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func newTestConsoleLoginProvider(cacheDir, loginSession string, oauth *fakeConsoleLoginOAuth) *ConsoleLoginRefreshableProvider {
	p := newConsoleLoginRefreshableProvider(loginSession, cacheDir)
	p.oauthClientFactory = func(string) ConsoleLoginOAuthClientAPI { return oauth }
	p.persist = true
	return p
}

func TestConsoleLogin_RefreshPersistsAndIsReusedByNewProvider(t *testing.T) {
	cacheDir := t.TempDir()
	session := "trn:iam::1:user/persist"
	path := writeExpiredLoginCache(t, cacheDir, session)
	oauth := &fakeConsoleLoginOAuth{}

	v, err := newTestConsoleLoginProvider(cacheDir, session, oauth).Retrieve()
	if err != nil {
		t.Fatal(err)
	}
	if v.AccessKeyID != "AK_NEW_1" {
		t.Fatalf("unexpected AK %q", v.AccessKeyID)
	}
	// 新 provider 等价于新进程：应直接使用写回的 access_token。
	v2, err := newTestConsoleLoginProvider(cacheDir, session, oauth).Retrieve()
	if err != nil {
		t.Fatal(err)
	}
	if v2.AccessKeyID != "AK_NEW_1" || atomic.LoadInt32(&oauth.calls) != 1 {
		t.Fatalf("expected reuse of persisted token, got AK=%q calls=%d", v2.AccessKeyID, oauth.calls)
	}

	obj, err := readTokenCacheObject(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(obj["id_token"]) != `"IDT"` || string(obj["refresh_token"]) != `"RT0"` {
		t.Fatalf("id_token / refresh_token not preserved: %s %s", obj["id_token"], obj["refresh_token"])
	}
	if !jsonValueEqual(obj["x_unknown"], json.RawMessage(`{"n":12345678901234567890}`)) {
		t.Fatalf("unknown field changed: %s", obj["x_unknown"])
	}
	if _, err := os.Stat(tokenCacheLockPath(path)); !os.IsNotExist(err) {
		t.Fatalf("lock file left behind: %v", err)
	}
}

func TestConsoleLogin_LogoutDuringRefreshDoesNotResurrectCache(t *testing.T) {
	cacheDir := t.TempDir()
	session := "trn:iam::1:user/logout"
	path := writeExpiredLoginCache(t, cacheDir, session)
	oauth := &fakeConsoleLoginOAuth{before: func() {
		if err := RemoveTokenCacheFile(path); err != nil {
			t.Error(err)
		}
	}}
	p := newTestConsoleLoginProvider(cacheDir, session, oauth)

	if _, err := p.Retrieve(); err != nil {
		t.Fatalf("credentials obtained before logout should still be returned: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("cache resurrected after logout: %v", err)
	}
	// 续期时不得用内存中的 refresh_token 绕过 logout。
	p.expiration = time.Now().Add(-time.Hour)
	if _, err := p.Retrieve(); err == nil || !strings.Contains(err.Error(), "CliConsoleLoginCacheMissing") {
		t.Fatalf("expected cache missing error after logout, got %v", err)
	}
}

func TestConsoleLogin_ConcurrentUpdateIsNotOverwritten(t *testing.T) {
	cacheDir := t.TempDir()
	session := "trn:iam::1:user/changed"
	path := writeExpiredLoginCache(t, cacheDir, session)
	newer := `{"login_session": "` + session + `", "access_token": {"access_key_id": "AK_OTHER", "secret_access_key": "S", "session_token": "T"}, "refresh_token": "RT_OTHER", "client_id": "client", "issued_at": "` +
		time.Now().UTC().Format(time.RFC3339) + `", "expires_in": 900}`
	oauth := &fakeConsoleLoginOAuth{before: func() {
		if err := SaveTokenCacheFile(path, []byte(newer)); err != nil {
			t.Error(err)
		}
	}}

	if _, err := newTestConsoleLoginProvider(cacheDir, session, oauth).Retrieve(); err != nil {
		t.Fatal(err)
	}
	obj, err := readTokenCacheObject(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(obj["refresh_token"]) != `"RT_OTHER"` {
		t.Fatalf("newer cache written by another process was overwritten: %s", obj["refresh_token"])
	}
}

func TestConsoleLogin_FreshLockSkipsWriteBack(t *testing.T) {
	cacheDir := t.TempDir()
	session := "trn:iam::1:user/busy"
	path := writeExpiredLoginCache(t, cacheDir, session)
	before, _ := ioutil.ReadFile(path)
	if err := ioutil.WriteFile(tokenCacheLockPath(path), []byte(`{"token":"someone-else"}`), 0600); err != nil {
		t.Fatal(err)
	}
	p := newTestConsoleLoginProvider(cacheDir, session, &fakeConsoleLoginOAuth{})

	v, err := p.Retrieve()
	if err != nil || v.AccessKeyID != "AK_NEW_1" {
		t.Fatalf("expected refreshed credentials, got %v %v", v, err)
	}
	if o := p.outcome; !o.refreshed || o.persisted || o.persistErr != nil {
		t.Fatalf("expected silent skip of write-back, got %+v", o)
	}
	after, _ := ioutil.ReadFile(path)
	if string(before) != string(after) {
		t.Fatal("cache must not be written while another process holds the lock")
	}
	if _, err := os.Stat(tokenCacheLockPath(path)); err != nil {
		t.Fatalf("fresh lock owned by another process was removed: %v", err)
	}
}

func TestConsoleLogin_StaleLockIsRemovedAndWrittenBack(t *testing.T) {
	cacheDir := t.TempDir()
	session := "trn:iam::1:user/stale"
	path := writeExpiredLoginCache(t, cacheDir, session)
	lockPath := tokenCacheLockPath(path)
	if err := ioutil.WriteFile(lockPath, nil, 0600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-tokenCacheLockStaleAfter - time.Second)
	if err := os.Chtimes(lockPath, old, old); err != nil {
		t.Fatal(err)
	}
	p := newTestConsoleLoginProvider(cacheDir, session, &fakeConsoleLoginOAuth{})

	if _, err := p.Retrieve(); err != nil {
		t.Fatal(err)
	}
	if o := p.outcome; !o.persisted || o.persistErr != nil {
		t.Fatalf("expected write-back after removing stale lock, got %+v", o)
	}
	if _, err := os.Stat(lockPath); !os.IsNotExist(err) {
		t.Fatalf("stale lock should be gone after write-back: %v", err)
	}
}

func TestConsoleLogin_WriteFailureOnlySkipsWriteBack(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	cacheDir := t.TempDir()
	session := "trn:iam::1:user/readonly"
	writeExpiredLoginCache(t, cacheDir, session)
	if err := os.Chmod(cacheDir, 0500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(cacheDir, 0700)
	p := newTestConsoleLoginProvider(cacheDir, session, &fakeConsoleLoginOAuth{})

	v, err := p.Retrieve()
	if err != nil || v.AccessKeyID != "AK_NEW_1" {
		t.Fatalf("expected refreshed credentials, got %v %v", v, err)
	}
	if o := p.outcome; o.persisted || o.persistErr == nil || !strings.Contains(o.persistErr.Error(), "CliConsoleLoginCachePersist") {
		t.Fatalf("expected persist error, got %+v", o)
	}
}

func TestSaveAndRemoveTokenCacheFile_RemoveLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.json")
	lockPath := tokenCacheLockPath(path)
	if err := ioutil.WriteFile(lockPath, []byte(`{"token":"other"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := SaveTokenCacheFile(path, []byte(`{"a":1}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(lockPath); !os.IsNotExist(err) {
		t.Fatalf("login should remove the lock: %v", err)
	}
	if err := ioutil.WriteFile(lockPath, []byte(`{"token":"other"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := RemoveTokenCacheFile(path); err != nil {
		t.Fatal(err)
	}
	_, lockErr := os.Stat(lockPath)
	_, cacheErr := os.Stat(path)
	if !os.IsNotExist(lockErr) || !os.IsNotExist(cacheErr) {
		t.Fatalf("logout should remove lock and cache: %v %v", lockErr, cacheErr)
	}
}

func TestTokenCacheLock_ReleaseOnlyRemovesOwnLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.json")
	lock, err := acquireTokenCacheLock(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := acquireTokenCacheLock(path); err != errTokenCacheLockBusy {
		t.Fatalf("second acquire should report busy, got %v", err)
	}
	// 模拟 login 删除锁后由其他进程重新获取。
	removeTokenCacheLock(path)
	other, err := acquireTokenCacheLock(path)
	if err != nil {
		t.Fatal(err)
	}
	lock.release()
	if _, err := os.Stat(tokenCacheLockPath(path)); err != nil {
		t.Fatalf("release removed a lock it does not own: %v", err)
	}
	other.release()
	if _, err := os.Stat(tokenCacheLockPath(path)); !os.IsNotExist(err) {
		t.Fatalf("owner release did not remove lock: %v", err)
	}
}

func TestPersistentCliProvider_RenewalWritesBackWithoutSecondRefresh(t *testing.T) {
	dir := t.TempDir()
	session := "trn:iam::1:user/persistent"
	var calls int32
	srv := newConsoleLoginOAuthServer(t, &calls)
	defer srv.Close()
	configPath := writeTempConfig(t, dir, map[string]interface{}{
		"current":  "p",
		"profiles": map[string]interface{}{"p": map[string]interface{}{"mode": "console-login", "login-session": session}},
	})
	path := writeExpiredLoginCache(t, filepath.Join(dir, "login", "cache"), session)
	obj, _ := readTokenCacheObject(path)
	obj["endpoint_url"] = mustMarshalJSON(srv.URL)
	data, _ := json.Marshal(obj)
	if err := ioutil.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}

	p := NewPersistentCliProvider(configPath, "p")
	creds := credentials.NewExpireAbleCredentials(p)
	for i := 0; i < 3; i++ {
		if _, err := creds.Get(); err != nil {
			t.Fatal(err)
		}
	}
	if atomic.LoadInt32(&calls) != 1 || p.LastPersistError() != nil {
		t.Fatalf("expected 1 refresh and successful write-back, calls=%d err=%v", calls, p.LastPersistError())
	}
	if v, err := NewCliCredentials(configPath, "p").Get(); err != nil || v.AccessKeyID != "AK_SRV_1" {
		t.Fatalf("default provider should reuse persisted token: %v %v", v, err)
	}
}

type fakeSsoOAuth struct{ calls int32 }

func (f *fakeSsoOAuth) CreateToken(ctx context.Context, req *CreateTokenRequest) (*CreateTokenResponse, error) {
	n := atomic.AddInt32(&f.calls, 1)
	return &CreateTokenResponse{AccessToken: fmt.Sprintf("SSO_AT_%d", n), ExpiresIn: 3600, TokenType: "Bearer"}, nil
}

type fakeSsoPortal struct{ tokens []string }

func (f *fakeSsoPortal) GetRoleCredentials(ctx context.Context, req *GetRoleCredentialsRequest) (*GetRoleCredentialsResponse, error) {
	f.tokens = append(f.tokens, req.AccessToken)
	return &GetRoleCredentialsResponse{RoleCredentials: RoleCredentials{
		AccessKeyID:     "AK_ROLE",
		SecretAccessKey: "SK_ROLE",
		SessionToken:    "TOKEN_ROLE",
		Expiration:      time.Now().Add(time.Hour).Unix(),
	}}, nil
}

func TestSso_RefreshPersistsAndIsReusedByNewProvider(t *testing.T) {
	dir := t.TempDir()
	path := SsoTokenCachePath(dir, "https://start", "s")
	data := fmt.Sprintf(`{"start_url":"https://start","session_name":"s","access_token":"SSO_AT_OLD","expires_at":%q,
"client_id":"cid","client_secret":"csec","client_secret_expires_at":%d,"refresh_token":"SSO_RT","region":"cn-beijing","x_unknown":true}`,
		time.Now().Add(-time.Hour).UTC().Format(time.RFC3339), time.Now().Add(24*time.Hour).Unix())
	if err := ioutil.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	oauth := &fakeSsoOAuth{}
	portal := &fakeSsoPortal{}
	newProvider := func() *SsoRefreshableProvider {
		p := newSsoRefreshableProvider(path, &cliProfile{AccountId: "1", RoleName: "r"}, "p", "cfg", "cn-beijing")
		p.oauthClientFactory = func(string) OAuthClientAPI { return oauth }
		p.portalClientFactory = func(string) PortalClientAPI { return portal }
		p.persist = true
		return p
	}

	for i := 0; i < 3; i++ {
		if _, err := newProvider().Retrieve(); err != nil {
			t.Fatal(err)
		}
	}
	if atomic.LoadInt32(&oauth.calls) != 1 {
		t.Fatalf("expected 1 OAuth refresh across providers, got %d", oauth.calls)
	}
	for _, tok := range portal.tokens {
		if tok != "SSO_AT_1" {
			t.Fatalf("portal called with unexpected access token %q", tok)
		}
	}
	obj, err := readTokenCacheObject(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(obj["refresh_token"]) != `"SSO_RT"` || string(obj["client_secret"]) != `"csec"` || string(obj["x_unknown"]) != "true" {
		t.Fatalf("fields not preserved: %v", obj)
	}
}

func TestConsoleLogin_DefaultProviderDoesNotWriteCache(t *testing.T) {
	cacheDir := t.TempDir()
	session := "trn:iam::1:user/default"
	path := writeExpiredLoginCache(t, cacheDir, session)
	before, _ := ioutil.ReadFile(path)
	oauth := &fakeConsoleLoginOAuth{}
	p := newTestConsoleLoginProvider(cacheDir, session, oauth)
	p.persist = false

	v, err := p.Retrieve()
	if err != nil || v.AccessKeyID != "AK_NEW_1" {
		t.Fatalf("expected in-memory refresh, got %v %v", v, err)
	}
	after, _ := ioutil.ReadFile(path)
	if string(before) != string(after) {
		t.Fatal("default provider must not write the cache")
	}
	if _, err := os.Stat(tokenCacheLockPath(path)); !os.IsNotExist(err) {
		t.Fatalf("default provider must not create a lock file: %v", err)
	}
}

func TestRefreshCliCredentials_PersistsConsoleLoginCache(t *testing.T) {
	dir := t.TempDir()
	session := "trn:iam::1:user/explicit"
	var calls int32
	srv := newConsoleLoginOAuthServer(t, &calls)
	defer srv.Close()
	configPath := writeTempConfig(t, dir, map[string]interface{}{
		"current":  "p",
		"profiles": map[string]interface{}{"p": map[string]interface{}{"mode": "console-login", "login-session": session}},
	})
	path := writeExpiredLoginCache(t, filepath.Join(dir, "login", "cache"), session)
	obj, _ := readTokenCacheObject(path)
	obj["endpoint_url"] = mustMarshalJSON(srv.URL)
	data, _ := json.Marshal(obj)
	if err := ioutil.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}

	r, err := RefreshCliCredentials(configPath, "p")
	if err != nil {
		t.Fatal(err)
	}
	if !r.Refreshed || !r.Persisted || r.PersistErr != nil {
		t.Fatalf("unexpected result %+v", r)
	}
	// 默认 provider 读取写回后的 cache，不再刷新。
	v, err := NewCliCredentials(configPath, "p").Get()
	if err != nil || v.AccessKeyID != r.Value.AccessKeyID || atomic.LoadInt32(&calls) != 1 {
		t.Fatalf("expected reuse of persisted token, got %v %v calls=%d", v, err, calls)
	}
	r2, err := RefreshCliCredentials(configPath, "p")
	if err != nil || r2.Refreshed {
		t.Fatalf("valid cache should not be refreshed again: %+v %v", r2, err)
	}
}

// ve 写入的 SSO cache 可能没有 client_secret_expires_at（或为 0），旧版 ve 视为不过期；
// 刷新路径不得因此要求重新登录。
func TestSso_MissingClientSecretExpiryIsTreatedAsNoExpiry(t *testing.T) {
	for _, field := range []string{``, `"client_secret_expires_at":0,`} {
		dir := t.TempDir()
		path := SsoTokenCachePath(dir, "https://start", "s")
		data := fmt.Sprintf(`{"start_url":"https://start","session_name":"s","access_token":"SSO_AT_OLD","expires_at":%q,
"client_id":"cid","client_secret":"csec",%s"refresh_token":"SSO_RT","region":"cn-beijing"}`,
			time.Now().Add(-time.Hour).UTC().Format(time.RFC3339), field)
		if err := ioutil.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		oauth := &fakeSsoOAuth{}
		p := newSsoRefreshableProvider(path, &cliProfile{AccountId: "1", RoleName: "r"}, "p", "cfg", "cn-beijing")
		p.oauthClientFactory = func(string) OAuthClientAPI { return oauth }
		p.portalClientFactory = func(string) PortalClientAPI { return &fakeSsoPortal{} }
		p.persist = true

		v, err := p.Retrieve()
		if err != nil || v.AccessKeyID != "AK_ROLE" || atomic.LoadInt32(&oauth.calls) != 1 {
			t.Fatalf("field %q: expected refresh to succeed, got %v err=%v calls=%d", field, v, err, oauth.calls)
		}
	}
}

func TestIsRefreshTokenExpired(t *testing.T) {
	cases := []struct {
		name    string
		expires int64
		want    bool
	}{
		{"missing", 0, false},
		{"negative", -1, false},
		{"future seconds", time.Now().Add(time.Hour).Unix(), false},
		{"future millis", time.Now().Add(time.Hour).UnixNano() / int64(time.Millisecond), false},
		{"past seconds", time.Now().Add(-time.Hour).Unix(), true},
	}
	for _, c := range cases {
		got, err := isRefreshTokenExpired(&SsoTokenCache{ClientSecretExpiresAt: c.expires})
		if err != nil || got != c.want {
			t.Fatalf("%s: got %v err=%v, want %v", c.name, got, err, c.want)
		}
	}
}

// 写回已持锁并重读 cache 后、rename 之前发生 logout / login：不得复活 cache 或覆盖新 login。
func TestConsoleLogin_LoginLogoutBeforeRenameWinsOverWriteBack(t *testing.T) {
	newLogin := []byte(`{"login_session":"x","access_token":{"access_key_id":"AK_LOGIN","secret_access_key":"S","session_token":"T"},"refresh_token":"RT_LOGIN"}`)
	cases := map[string]func(path string){
		"logout": func(path string) {
			if err := RemoveTokenCacheFile(path); err != nil {
				t.Error(err)
			}
		},
		"login": func(path string) {
			if err := SaveTokenCacheFile(path, newLogin); err != nil {
				t.Error(err)
			}
		},
		"lock replaced by another writer": func(path string) {
			removeTokenCacheLock(path)
			if _, err := createTokenCacheLock(tokenCacheLockPath(path)); err != nil {
				t.Error(err)
			}
		},
	}
	for name, interfere := range cases {
		t.Run(name, func(t *testing.T) {
			cacheDir := t.TempDir()
			session := "trn:iam::1:user/race"
			path := writeExpiredLoginCache(t, cacheDir, session)
			before, _ := ioutil.ReadFile(path)
			old := tokenCacheBeforeRename
			defer func() { tokenCacheBeforeRename = old }()
			tokenCacheBeforeRename = func() { interfere(path) }

			v, err := newTestConsoleLoginProvider(cacheDir, session, &fakeConsoleLoginOAuth{}).Retrieve()
			if err != nil || v.AccessKeyID != "AK_NEW_1" {
				t.Fatalf("refreshed credentials must still be returned: %v %v", v, err)
			}
			data, err := ioutil.ReadFile(path)
			switch name {
			case "logout":
				if !os.IsNotExist(err) {
					t.Fatalf("cache resurrected after logout: %s", data)
				}
			case "login":
				if string(data) != string(newLogin) {
					t.Fatalf("login overwritten by write-back: %s", data)
				}
			default:
				if string(data) != string(before) {
					t.Fatalf("write-back went ahead without holding the lock: %s", data)
				}
			}
			matches, _ := filepath.Glob(filepath.Join(cacheDir, ".*.tmp-*"))
			if len(matches) != 0 {
				t.Fatalf("temp files left behind: %v", matches)
			}
		})
	}
}
