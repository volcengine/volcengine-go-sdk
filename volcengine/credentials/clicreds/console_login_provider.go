package clicreds

import (
	"context"
	"crypto/sha1"
	"encoding/json"
	"fmt"
	"io/ioutil"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/volcengine/volcengine-go-sdk/volcengine/credentials"
	"github.com/volcengine/volcengine-go-sdk/volcengine/volcengineerr"
)

// consoleLoginBaselineKeys 是写回前用于判断 cache 是否已被其他进程更新的字段。
var consoleLoginBaselineKeys = []string{
	"login_session", "client_id", "endpoint_url",
	"access_token", "refresh_token", "issued_at", "expires_in",
}

// ConsoleLoginRefreshableProvider 提供 console-login 模式的凭证解析与续期。
//
// 契约：
//   - 每次需要续期时都从磁盘读取 login cache，不在内存中保留 refresh_token；
//     cache 已被删除（ve logout）时直接报错，不会用旧 refresh_token 续期。
//   - cache 中的 access_token 未过期时直接使用（其他进程刷新后写回的结果）。
//   - 已过期时用 cache 中的 refresh_token 调 OAuth refresh。默认只更新内存；
//     persist 为 true 时（RefreshCliCredentials / RefreshConsoleLoginToken）再按
//     共享 cache 协议写回（见 token_cache_store.go），供 ve 及其他进程复用。
//   - 写回失败不影响本次返回的凭证，结果记录在 outcome 中。
//   - 进程内并发使用 mu 串行化 refresh。
type ConsoleLoginRefreshableProvider struct {
	loginSession string
	cacheDir     string
	// oauthClientFactory 接收 endpoint URL 返回 OAuth 客户端，便于在测试中
	// 注入 httptest.Server。生产路径使用 defaultConsoleLoginOAuthFactory。
	oauthClientFactory func(endpointURL string) ConsoleLoginOAuthClientAPI
	// persist 为 true 时把刷新结果写回 cache。
	persist bool
	// outcome 记录最近一次 refreshLocked 的刷新 / 写回结果。
	outcome refreshOutcome

	mu          sync.Mutex
	creds       credentials.Value
	expiration  time.Time
	initialized bool
}

// newConsoleLoginRefreshableProvider 构造默认配置的 provider。
func newConsoleLoginRefreshableProvider(loginSession, cacheDir string) *ConsoleLoginRefreshableProvider {
	return &ConsoleLoginRefreshableProvider{
		loginSession:       loginSession,
		cacheDir:           cacheDir,
		oauthClientFactory: defaultConsoleLoginOAuthFactory,
	}
}

// defaultConsoleLoginOAuthFactory 生产环境使用，按 cache 中的 endpoint_url
// 实例化 OAuth 客户端；空字符串时回退到 defaultConsoleLoginEndpoint。
func defaultConsoleLoginOAuthFactory(endpointURL string) ConsoleLoginOAuthClientAPI {
	return NewConsoleLoginOAuthClient(&ConsoleLoginOAuthClientConfig{
		EndpointURL: endpointURL,
	})
}

// Retrieve 返回当前可用的凭证；如内存状态过期则触发一次同步 refresh。
func (p *ConsoleLoginRefreshableProvider) Retrieve() (credentials.Value, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if !p.initialized || p.isExpiredLocked() {
		if err := p.refreshLocked(); err != nil {
			return credentials.Value{ProviderName: CliProviderName}, err
		}
	}
	return p.creds, nil
}

// IsExpired 描述"下次 Retrieve 是否需要 refresh"。
func (p *ConsoleLoginRefreshableProvider) IsExpired() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.initialized {
		return true
	}
	return p.isExpiredLocked()
}

func (p *ConsoleLoginRefreshableProvider) isExpiredLocked() bool {
	if p.expiration.IsZero() {
		return true
	}
	// 保留 1 分钟安全余量，避免边界期返回即将过期的 STS。
	return !time.Now().Before(p.expiration.Add(-time.Minute))
}

// refreshLocked 是核心刷新流程；调用方必须已持有 p.mu。
//
// 流程：
//  1. 从磁盘读取 cache；读取失败（含已 logout）直接报错。
//  2. cache 中的 access_token 尚未过期则直接使用，不调网络。
//  3. 否则用 cache 中的 refresh_token 调 OAuth refresh，并写回 cache。
func (p *ConsoleLoginRefreshableProvider) refreshLocked() error {
	p.outcome = refreshOutcome{}
	cachePath, err := p.cachePath()
	if err != nil {
		return err
	}
	cache, raw, err := p.loadCacheFromDisk(cachePath)
	if err != nil {
		return err
	}

	if exp, ok := tryParseConsoleLoginAccessTokenAndExpiration(cache); ok {
		return p.applyCredentials(cache.AccessToken, exp)
	}

	issuedAt := time.Now().UTC()
	resp, err := p.requestRefresh(context.Background(), cache)
	if err != nil {
		return err
	}

	accessToken := consoleLoginAccessTokenJSON(resp.AccessToken)
	exp := issuedAt.Add(time.Duration(resp.ExpiresIn) * time.Second)
	if _, err := parseConsoleLoginAccessToken(accessToken); err != nil {
		return volcengineerr.New(
			"CliConsoleLoginAccessTokenInvalid",
			"console-login refresh succeeded but the new access_token could not be parsed into STS credentials",
			err,
		)
	}
	if err := p.applyCredentials(accessToken, exp); err != nil {
		return err
	}
	p.outcome.refreshed = true
	if !p.persist {
		return nil
	}

	patch := map[string]json.RawMessage{
		"access_token": accessToken,
		"issued_at":    mustMarshalJSON(issuedAt.Format(time.RFC3339)),
		"expires_in":   mustMarshalJSON(resp.ExpiresIn),
	}
	// refresh_token 等字段仅当服务端返回新值时更新（与 ve cli 行为对齐）。
	setIfNotEmpty(patch, "refresh_token", resp.RefreshToken)
	setIfNotEmpty(patch, "token_type", resp.TokenType)
	setIfNotEmpty(patch, "id_token", resp.IDToken)
	setIfNotEmpty(patch, "scope", resp.Scope)
	p.outcome.persisted, p.outcome.persistErr = persistRefreshedToken(cachePath, raw, consoleLoginBaselineKeys, patch, "CliConsoleLoginCachePersist")
	return nil
}

// requestRefresh 调 OAuth /token 续期。
func (p *ConsoleLoginRefreshableProvider) requestRefresh(ctx context.Context, cache *LoginTokenCache) (*ConsoleLoginTokenResponse, error) {
	if strings.TrimSpace(cache.RefreshToken) == "" {
		return nil, volcengineerr.New(
			"CliConsoleLoginRefreshTokenMissing",
			fmt.Sprintf("console-login cache for login_session %q has expired and does not contain refresh_token; please run 've login' first", p.loginSession),
			nil,
		)
	}
	if strings.TrimSpace(cache.ClientID) == "" {
		return nil, volcengineerr.New(
			"CliConsoleLoginClientIDMissing",
			fmt.Sprintf("console-login cache for login_session %q does not contain client_id; please run 've login' to regenerate", p.loginSession),
			nil,
		)
	}

	client := p.oauthClientFactory(cache.EndpointURL)
	resp, err := client.RefreshToken(ctx, &ConsoleLoginRefreshTokenRequest{
		ClientID:     cache.ClientID,
		Scope:        cache.Scope,
		RefreshToken: cache.RefreshToken,
	})
	if err != nil {
		if isRefreshTokenInvalidErr(err) {
			return nil, volcengineerr.New(
				"CliConsoleLoginRefreshTokenExpired",
				"console-login refresh token has been rejected by signin service; please run 've login' to re-authenticate",
				err,
			)
		}
		return nil, volcengineerr.New(
			"CliConsoleLoginRefreshTokenFailed",
			"failed to refresh console-login access token; please run 've login' to re-authenticate",
			err,
		)
	}
	return resp, nil
}

// applyCredentials 把解析后的 STS 写入 p.creds 并设置 expiration。
func (p *ConsoleLoginRefreshableProvider) applyCredentials(accessToken json.RawMessage, exp time.Time) error {
	creds, err := parseConsoleLoginAccessToken(accessToken)
	if err != nil {
		return volcengineerr.New(
			"CliConsoleLoginAccessTokenInvalid",
			"console-login access_token could not be parsed into STS credentials",
			err,
		)
	}
	p.creds = credentials.Value{
		AccessKeyID:     creds.AccessKeyID,
		SecretAccessKey: creds.SecretAccessKey,
		SessionToken:    creds.SessionToken,
		ProviderName:    CliProviderName,
	}
	p.expiration = exp
	p.initialized = true
	return nil
}

// loadCacheFromDisk 读取 login cache 文件，同时返回解码结果和原始 JSON 对象。
func (p *ConsoleLoginRefreshableProvider) loadCacheFromDisk(cachePath string) (*LoginTokenCache, map[string]json.RawMessage, error) {
	data, err := ioutil.ReadFile(cachePath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil, volcengineerr.New(
				"CliConsoleLoginCacheMissing",
				fmt.Sprintf("console-login token cache file %s does not exist; please run 've login' first", cachePath),
				err,
			)
		}
		return nil, nil, volcengineerr.New(
			"CliConsoleLoginCacheLoad",
			fmt.Sprintf("failed to load console-login token cache file %s", cachePath),
			err,
		)
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil, nil, volcengineerr.New(
			"CliConsoleLoginCacheEmpty",
			fmt.Sprintf("console-login token cache file %s was empty", cachePath),
			nil,
		)
	}
	var cache LoginTokenCache
	var raw map[string]json.RawMessage
	err = json.Unmarshal(data, &raw)
	if err == nil {
		err = json.Unmarshal(data, &cache)
	}
	if err != nil || raw == nil {
		return nil, nil, volcengineerr.New(
			"CliConsoleLoginCacheUnmarshal",
			fmt.Sprintf("failed to unmarshal console-login token cache file %s", cachePath),
			err,
		)
	}
	return &cache, raw, nil
}

// cachePath 复用 sha1(login_session) 命名规则，与 ve cli 保持一致。
func (p *ConsoleLoginRefreshableProvider) cachePath() (string, error) {
	if strings.TrimSpace(p.cacheDir) == "" {
		return "", volcengineerr.New(
			"CliConsoleLoginCacheDirMissing",
			fmt.Sprintf("console-login provider for login_session %q has no cache directory", p.loginSession),
			nil,
		)
	}
	return LoginTokenCachePath(p.cacheDir, p.loginSession), nil
}

func loginCacheFileName(loginSession string) string {
	return fmt.Sprintf("%x.json", sha1.Sum([]byte(loginSession)))
}

// consoleLoginAccessTokenJSON 按 ve cli 的存储方式保存 access_token：内容本身
// 是 JSON 时原样保存，否则保存为 JSON 字符串。
func consoleLoginAccessTokenJSON(accessToken string) json.RawMessage {
	if json.Valid([]byte(accessToken)) {
		return json.RawMessage(accessToken)
	}
	return mustMarshalJSON(accessToken)
}

func mustMarshalJSON(v interface{}) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

func setIfNotEmpty(patch map[string]json.RawMessage, key, value string) {
	if strings.TrimSpace(value) != "" {
		patch[key] = mustMarshalJSON(value)
	}
}

// tryParseConsoleLoginAccessTokenAndExpiration 尝试解析 cache 的 access_token
// 并按 issued_at + expires_in 计算到期时间；任一缺失或过期则返回 false。
func tryParseConsoleLoginAccessTokenAndExpiration(cache *LoginTokenCache) (time.Time, bool) {
	if cache == nil {
		return time.Time{}, false
	}
	exp, err := consoleLoginCacheExpiration(cache)
	if err != nil {
		return time.Time{}, false
	}
	if !time.Now().Before(exp.Add(-time.Minute)) {
		return time.Time{}, false
	}
	if _, err := parseConsoleLoginAccessToken(cache.AccessToken); err != nil {
		return time.Time{}, false
	}
	return exp, true
}

// isRefreshTokenInvalidErr 抽出 unwrap 逻辑，便于上层只判定语义层错误。
func isRefreshTokenInvalidErr(err error) bool {
	if err == nil {
		return false
	}
	type unwrapper interface {
		Unwrap() error
	}
	cur := err
	for cur != nil {
		if apiErr, ok := cur.(*ConsoleLoginOAuthAPIError); ok {
			return apiErr.IsRefreshTokenInvalid()
		}
		uw, ok := cur.(unwrapper)
		if !ok {
			break
		}
		cur = uw.Unwrap()
	}
	return false
}
