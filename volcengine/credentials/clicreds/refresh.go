package clicreds

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/volcengine/volcengine-go-sdk/volcengine/credentials"
	"github.com/volcengine/volcengine-go-sdk/volcengine/volcengineerr"
)

// RefreshResult 描述一次主动刷新的结果。
type RefreshResult struct {
	// Value 是可用的凭证。只要 RefreshCliCredentials 未返回 error 就有效。
	Value credentials.Value
	// Refreshed 表示本次调用了 OAuth refresh；cache 中的 token 仍有效时为 false。
	Refreshed bool
	// Persisted 表示刷新结果已写回 token cache。
	Persisted bool
	// PersistErr 是写回失败的原因（如目录不可写、磁盘已满）。凭证本身仍然可用，
	// 下一个进程会重新刷新。其他进程正在写回、cache 已被 logout 删除或已被其他
	// 进程更新时不写回，此时 Persisted 为 false 且 PersistErr 为 nil。
	PersistErr error
}

type refreshOutcome struct {
	refreshed  bool
	persisted  bool
	persistErr error
}

// RefreshCliCredentials 主动解析 CLI profile 的凭证；对 console-login 与 SSO 模式，
// token 过期时用 refresh_token 刷新，并按共享 cache 协议（见 token_cache_store.go）
// 写回 token cache，供 ve 及其他进程复用。其他模式不涉及 token cache，直接返回凭证。
//
// configPath、profile 的含义与 NewCliProvider 相同。默认的 NewCliProvider /
// NewCliCredentials 只在内存中刷新，不写回 cache。
func RefreshCliCredentials(configPath, profile string) (*RefreshResult, error) {
	p := NewPersistentCliProvider(configPath, profile)
	value, err := p.Retrieve()
	if err != nil {
		return nil, err
	}
	result := &RefreshResult{Value: value}
	switch d := p.delegate.(type) {
	case *ConsoleLoginRefreshableProvider:
		result.applyOutcome(d.outcome)
	case *SsoRefreshableProvider:
		result.applyOutcome(d.outcome)
	}
	return result, nil
}

// NewPersistentCliProvider 返回与 NewCliProvider 相同、但续期时按共享 cache 协议
// 写回 token cache 的 provider，适合 ve 等长期复用同一凭证对象的调用方：首次获取
// 与后续到期续期都会写回，不必再单独调用 RefreshCliCredentials。
// 写回失败的原因可通过 LastPersistError 获取。
func NewPersistentCliProvider(configPath, profile string) *CliProvider {
	p := NewCliProvider(configPath, profile)
	p.persist = true
	return p
}

// LastPersistError 返回最近一次续期写回 token cache 失败的原因；未失败、未写回
// （其他进程正在写回、cache 已删除或已更新）或非 console-login / SSO 模式时为 nil。
func (p *CliProvider) LastPersistError() error {
	switch d := p.delegate.(type) {
	case *ConsoleLoginRefreshableProvider:
		d.mu.Lock()
		defer d.mu.Unlock()
		return d.outcome.persistErr
	case *SsoRefreshableProvider:
		d.mu.Lock()
		defer d.mu.Unlock()
		return d.outcome.persistErr
	}
	return nil
}

// RefreshConsoleLoginToken 与 RefreshCliCredentials 相同，但直接操作 cacheDir 下
// loginSession 对应的 console-login cache，供已自行解析出 login-session 与 cache
// 目录的调用方（如 ve CLI）使用。
func RefreshConsoleLoginToken(cacheDir, loginSession string) (*RefreshResult, error) {
	if strings.TrimSpace(loginSession) == "" {
		return nil, volcengineerr.New("CliConfigLoginSessionMissing", "login session is empty; run 've login' first", nil)
	}
	p := newConsoleLoginRefreshableProvider(loginSession, cacheDir)
	p.persist = true
	value, err := p.Retrieve()
	if err != nil {
		return nil, err
	}
	result := &RefreshResult{Value: value}
	result.applyOutcome(p.outcome)
	return result, nil
}

func (r *RefreshResult) applyOutcome(o refreshOutcome) {
	r.Refreshed = o.refreshed
	r.Persisted = o.persisted
	r.PersistErr = o.persistErr
}

// persistRefreshedToken 把刷新结果写回 cache。其他进程正在写回、cache 已被删除或
// 已被其他进程更新时不写回也不报错；其他失败以 code 包装后返回，不影响已取得的凭证。
func persistRefreshedToken(path string, baseline map[string]json.RawMessage, keys []string, patch map[string]json.RawMessage, code string) (bool, error) {
	err := commitTokenCacheRefresh(path, baseline, keys, patch)
	switch err {
	case nil:
		return true, nil
	case errTokenCacheLockBusy, errTokenCacheLockLost, errTokenCacheGone, errTokenCacheChanged:
		return false, nil
	}
	return false, volcengineerr.New(code, fmt.Sprintf("refreshed token could not be saved to %s", path), err)
}
