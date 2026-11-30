package clicreds

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/ioutil"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

// 共享 token cache 协议（ve CLI 与各语言 SDK 共用）：
//
//   - 刷新 OAuth token 不加锁；signin / SSO 刷新不会使旧 refresh_token 和已签发
//     的 STS 失效，并发刷新只会多调用几次接口。
//   - 主动刷新的写回持有 <cache>.lock（O_EXCL 原子创建，释放时只删除自己的锁）。
//     锁已存在且不超过 tokenCacheLockStaleAfter（按锁文件 mtime）则跳过写回；
//     超过则视为残留，删除后再尝试一次。两个进程同时删除残留锁时可能同时写回，
//     每次写回都是完整文件的原子替换且凭证都有效，因此无害。
//   - 持锁后重读 cache：文件已不存在（已 logout）则不重建；刷新前读到的基线字段
//     已变化（其他进程已刷新或重新 login）则放弃写回。
//   - 写回以磁盘上最新的 JSON 为基底，只覆盖本次更新的字段，保留未知字段；
//     通过同目录临时文件 + rename 原子替换。任何失败都只跳过写回。
//   - rename 之前再次检查：锁文件仍存在且 token 仍是自己写入的，cache 文件仍存在
//     且与持锁重读的内容逐字节一致；任一不满足（期间发生了 login / logout 或其他
//     写入）则删除临时文件并跳过写回。检查与 rename 之间仍有极小窗口，无法完全消除。
//   - login / logout 优先级最高：先删除 <cache>.lock，再写入或删除 cache，不等锁。
const tokenCacheLockSuffix = ".lock"

var (
	// tokenCacheLockStaleAfter 是锁文件被视为残留的年龄（写回本身是毫秒级）。
	tokenCacheLockStaleAfter = 10 * time.Second
	// tokenCacheRenameRetryWait 是 Windows 下目标文件被临时占用时的重试上限。
	tokenCacheRenameRetryWait = time.Second
	tokenCacheRetryPeriod     = 10 * time.Millisecond
	// tokenCacheBeforeRename 仅供测试：在写回的 rename 之前调用，用于模拟并发 login / logout。
	tokenCacheBeforeRename = func() {}
)

var (
	errTokenCacheLockBusy = errors.New("token cache is locked by another process")
	errTokenCacheGone     = errors.New("token cache no longer exists")
	errTokenCacheChanged  = errors.New("token cache was updated by another process")
	errTokenCacheLockLost = errors.New("token cache lock was removed or taken over by another process")
)

type tokenCacheLock struct {
	path  string
	token string
}

func tokenCacheLockPath(cachePath string) string {
	return cachePath + tokenCacheLockSuffix
}

// acquireTokenCacheLock 以 O_EXCL 创建锁文件，不等待。锁已存在且未超过
// tokenCacheLockStaleAfter 时返回 errTokenCacheLockBusy；超过则删除残留锁后再试一次。
func acquireTokenCacheLock(cachePath string) (*tokenCacheLock, error) {
	lockPath := tokenCacheLockPath(cachePath)
	lock, err := createTokenCacheLock(lockPath)
	if err == nil || err != errTokenCacheLockBusy {
		return lock, err
	}
	fi, statErr := os.Stat(lockPath)
	if statErr == nil && time.Since(fi.ModTime()) <= tokenCacheLockStaleAfter {
		return nil, errTokenCacheLockBusy
	}
	// 残留锁（或刚被释放）：删除后再试一次；其他进程同时删除也无害。
	_ = os.Remove(lockPath)
	return createTokenCacheLock(lockPath)
}

func createTokenCacheLock(lockPath string) (*tokenCacheLock, error) {
	token, err := newLockToken()
	if err != nil {
		return nil, err
	}
	hostname, _ := os.Hostname()
	content, _ := json.Marshal(map[string]interface{}{
		"token":      token,
		"pid":        os.Getpid(),
		"host":       hostname,
		"created_at": time.Now().UTC().Format(time.RFC3339),
	})
	f, err := os.OpenFile(lockPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		if isLockBusyErr(err) {
			return nil, errTokenCacheLockBusy
		}
		return nil, fmt.Errorf("failed to create token cache lock %s: %w", lockPath, err)
	}
	_, werr := f.Write(content)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		_ = os.Remove(lockPath)
		return nil, fmt.Errorf("failed to write token cache lock %s: %w", lockPath, werr)
	}
	return &tokenCacheLock{path: lockPath, token: token}, nil
}

// isLockBusyErr 判断创建锁文件失败是否表示锁已被持有。Windows 上删除中的
// 锁文件可能短暂返回 access denied，也按占用处理。
func isLockBusyErr(err error) bool {
	if os.IsExist(err) {
		return true
	}
	return runtime.GOOS == "windows" && os.IsPermission(err)
}

// held 报告锁文件是否仍存在且仍是自己创建的（按写入的 token 判断）。
func (l *tokenCacheLock) held() bool {
	if l == nil {
		return false
	}
	data, err := ioutil.ReadFile(l.path)
	if err != nil {
		return false
	}
	var content struct {
		Token string `json:"token"`
	}
	return json.Unmarshal(data, &content) == nil && content.Token == l.token
}

// release 仅删除自己创建的锁文件。
func (l *tokenCacheLock) release() {
	if l.held() {
		_ = os.Remove(l.path)
	}
}

func newLockToken() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("failed to generate token cache lock token: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// readTokenCacheObject 读取 cache 文件为原始 JSON 对象，保留未知字段的原始字节。
func readTokenCacheObject(path string) (map[string]json.RawMessage, error) {
	data, err := ioutil.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return parseTokenCacheObject(path, data)
}

func parseTokenCacheObject(path string, data []byte) (map[string]json.RawMessage, error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(data, &obj); err != nil {
		return nil, err
	}
	if obj == nil {
		return nil, fmt.Errorf("token cache %s is not a JSON object", path)
	}
	return obj, nil
}

// commitTokenCacheRefresh 持锁把刷新结果写回 cache。
//
// baseline 是刷新前读到的 cache；baselineKeys 中任一字段在磁盘上已变化时返回
// errTokenCacheChanged 且不写入；cache 不存在时返回 errTokenCacheGone；锁被
// 其他进程持有时返回 errTokenCacheLockBusy。rename 前再次确认锁仍属于自己
// （否则 errTokenCacheLockLost）且 cache 与持锁重读的内容逐字节一致（否则
// errTokenCacheGone / errTokenCacheChanged），避免覆盖期间发生的 login / logout。
func commitTokenCacheRefresh(path string, baseline map[string]json.RawMessage, baselineKeys []string, patch map[string]json.RawMessage) error {
	lock, err := acquireTokenCacheLock(path)
	if err != nil {
		return err
	}
	defer lock.release()

	original, err := ioutil.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return errTokenCacheGone
		}
		return fmt.Errorf("failed to reload token cache %s: %w", path, err)
	}
	current, err := parseTokenCacheObject(path, original)
	if err != nil {
		return fmt.Errorf("failed to reload token cache %s: %w", path, err)
	}
	for _, key := range baselineKeys {
		if !jsonValueEqual(baseline[key], current[key]) {
			return errTokenCacheChanged
		}
	}
	for key, value := range patch {
		current[key] = value
	}
	data, err := json.MarshalIndent(current, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to encode token cache %s: %w", path, err)
	}
	return writeFileAtomic(path, data, func() error {
		tokenCacheBeforeRename()
		return verifyTokenCacheUnchanged(lock, path, original)
	})
}

// verifyTokenCacheUnchanged 在 rename 前确认锁仍属于自己、cache 仍与持锁重读的
// 内容逐字节一致；login / logout 会先删除锁再写入或删除 cache，二者任一变化都
// 说明期间发生了 login / logout 或其他写入，此时放弃写回。
func verifyTokenCacheUnchanged(lock *tokenCacheLock, path string, original []byte) error {
	if !lock.held() {
		return errTokenCacheLockLost
	}
	data, err := ioutil.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return errTokenCacheGone
		}
		return fmt.Errorf("failed to re-check token cache %s: %w", path, err)
	}
	if !bytes.Equal(data, original) {
		return errTokenCacheChanged
	}
	return nil
}

func jsonValueEqual(a, b json.RawMessage) bool {
	var ca, cb bytes.Buffer
	if len(a) == 0 || len(b) == 0 {
		return len(a) == len(b)
	}
	if json.Compact(&ca, a) != nil || json.Compact(&cb, b) != nil {
		return bytes.Equal(a, b)
	}
	return bytes.Equal(ca.Bytes(), cb.Bytes())
}

// writeFileAtomic 通过同目录临时文件 + rename 替换 path，权限为 0600。
// 不会先删除目标文件，避免出现 cache 缺失窗口。
func writeFileAtomic(path string, data []byte, beforeRename func() error) (retErr error) {
	dir := filepath.Dir(path)
	tmp, err := ioutil.TempFile(dir, "."+filepath.Base(path)+".tmp-")
	if err != nil {
		return fmt.Errorf("failed to create temp file for %s: %w", path, err)
	}
	tmpName := tmp.Name()
	defer func() {
		if retErr != nil {
			_ = tmp.Close()
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0600); err != nil && runtime.GOOS != "windows" {
		return fmt.Errorf("failed to set permissions on %s: %w", tmpName, err)
	}
	if _, err := tmp.Write(data); err != nil {
		return fmt.Errorf("failed to write %s: %w", tmpName, err)
	}
	if err := tmp.Sync(); err != nil {
		return fmt.Errorf("failed to sync %s: %w", tmpName, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("failed to close %s: %w", tmpName, err)
	}
	if beforeRename != nil {
		if err := beforeRename(); err != nil {
			return err
		}
	}
	if err := renameReplace(tmpName, path); err != nil {
		return fmt.Errorf("failed to replace %s: %w", path, err)
	}
	// rename 已生效；目录同步失败只影响掉电持久性，不回滚也不重刷。
	syncDir(dir)
	return nil
}

// renameReplace 在 Windows 上对目标文件被其他进程短暂打开导致的失败做有界重试。
func renameReplace(from, to string) error {
	deadline := time.Now().Add(tokenCacheRenameRetryWait)
	for {
		err := os.Rename(from, to)
		if err == nil || runtime.GOOS != "windows" || !time.Now().Before(deadline) {
			return err
		}
		time.Sleep(tokenCacheRetryPeriod)
	}
}

func syncDir(dir string) {
	if runtime.GOOS == "windows" {
		return
	}
	d, err := os.Open(dir)
	if err != nil {
		return
	}
	_ = d.Sync()
	_ = d.Close()
}

// LoginTokenCachePath 返回 console-login 模式下 loginSession 对应的 cache 路径，
// 与 ve CLI 的命名规则一致：<cacheDir>/sha1(loginSession).json。
func LoginTokenCachePath(cacheDir, loginSession string) string {
	return filepath.Join(cacheDir, loginCacheFileName(loginSession))
}

// SsoTokenCachePath 返回 SSO 模式下 (startURL, sessionName) 对应的 cache 路径，
// 与 ve CLI 的命名规则一致。
func SsoTokenCachePath(cacheDir, startURL, sessionName string) string {
	return filepath.Join(cacheDir, tokenCacheFileName(startURL, sessionName))
}

// SaveTokenCacheFile 写入 token cache（用于 ve login 等写入场景）。login 优先级
// 最高：先删除 cache 锁，再原子替换 cache 文件，不等待其他进程。
// data 必须是完整的 JSON 对象。
func SaveTokenCacheFile(path string, data []byte) error {
	if !json.Valid(data) {
		return fmt.Errorf("token cache data for %s is not valid JSON", path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return fmt.Errorf("failed to create token cache directory for %s: %w", path, err)
	}
	removeTokenCacheLock(path)
	return writeFileAtomic(path, data, nil)
}

// RemoveTokenCacheFile 删除 token cache（用于 logout）。logout 优先级最高：先删除
// cache 锁，再删除 cache 文件；文件不存在时视为成功。
func RemoveTokenCacheFile(path string) error {
	removeTokenCacheLock(path)
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func removeTokenCacheLock(cachePath string) {
	_ = os.Remove(tokenCacheLockPath(cachePath))
}
