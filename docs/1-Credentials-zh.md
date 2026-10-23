[← 概览](0-Overview-zh.md) | 访问凭据[(English)](1-Credentials.md) | [Endpoint 配置 →](2-Endpoint-zh.md)

---

## 访问凭据

火山引擎 Go SDK 支持多种认证方式，开发者可根据业务需求选择合适的方式接入。

绑定到 session 的内置 STS/OIDC/SAML Provider 按以下顺序选择代理：显式
`ProxyURL` > 与 STS 请求协议对应的客户端 `HTTPProxy`/`HTTPSProxy` > 原传输层行为。
下方示例未配置客户端代理。零配置 OIDC/SAML 使用标准默认 Transport，并遵循环境
代理变量；AssumeRole 保留上游 Transport，其代理与 TLS 行为可能不同。Session 和
服务客户端构造时绑定独立 Provider 快照与缓存，之后修改源 Provider 不影响已有绑定。
独立调用 STS 的一次性接口没有客户端代理兜底层，详见[代理配置](4-Proxy-zh.md)。

### 凭证提供者概览

| 提供者 | 用途 | 自动刷新 | 典型场景 |
| --- | --- | --- | --- |
| `StaticCredentials` | 静态 AK/SK(/Token) | 否 | 长期服务端凭证 |
| `EnvCredentials` | 从环境变量读取 | 否 | CI/CD 和容器环境注入 |
| `StsCredentials` | STS AssumeRole | 是 | 基于角色的临时凭证 |
| `OIDCCredentialsProvider` | STS AssumeRoleWithOIDC | 是 | OIDC 联合身份认证 |
| `SAMLCredentialsProvider` | STS AssumeRoleWithSAML | 是 | SAML 联合身份认证 |
| `CliProvider` | 从 `~/.volcengine/config.json` 读取 | 取决于 mode | 复用 CLI 登录/配置 |
| `EcsRoleProvider` | 从 ECS IMDS (IMDSv2) 读取 | 是 | ECS 实例角色凭证 |
| `DefaultCredentialProvider` | 4 步凭证链 | 取决于委托的提供者 | 应用代码中无需 AK/SK |

环境变量设置可以参考 [环境变量](EnvironmentVariables-zh.md)。

### AK、SK设置

AK/SK 是由火山引擎用户在控制台创建的一对永久访问密钥。SDK 使用该密钥对每次请求进行签名，从而完成身份验证。

> ⚠️ **注意事项**
>
> 1. 不得在客户端嵌入或暴露 AK/SK。
> 2. 推荐使用配置中心或环境变量存储密钥。
> 3. 配置合理的最小权限访问策略。

```go
func main() {
	ak, sk, region := "Your AK", "Your SK", "cn-beijing"
	config := volcengine.NewConfig().
		WithRegion(region).
		// 1. credentials.NewStaticCredentials 是输入静态ak和sk可能泄漏会导致AK/SK泄漏，生产环境不能这样使用
		WithCredentials(credentials.NewStaticCredentials(ak, sk, ""))
		// 2. credentials.NewEnvCredentials() 不用传入任何参数，会从环境变量中读取：VOLCENGINE_ACCESS_KEY、VOLCENGINE_SECRET_KEY、VOLCENGINE_SESSION_TOKEN，生产环境建议使用这个
		// WithCredentials(credentials.NewEnvCredentials())

	sess, err := session.NewSession(config)
	if err != nil {
		panic(err)
	}
}
```

### STS Token设置

STS（Security Token Service）是火山引擎提供的临时访问凭证机制。开发者通过服务端调用 STS 接口获取临时凭证（临时 AK、SK 和 Token），有效期可配置，适用于安全要求较高的场景。

> ⚠️ **注意事项**
>
> 1. 最小权限：仅授予调用方访问所需资源的最小权限，避免使用 * 通配符授予全资源、全操作权限。
> 2. 设置合理的有效期: 请根据实际情况设置合理有效期，越短越安全，建议不要超过1小时。

```go
func main() {
	ak, sk, token, region := "Your AK", "Your SK", "Your token", "cn-beijing"
	config := volcengine.NewConfig().
		WithRegion(region).
		// 1. credentials.NewStaticCredentials 是输入静态ak和sk可能泄漏会导致AK/SK泄漏，生产环境不推荐这样使用
		WithCredentials(credentials.NewStaticCredentials(ak, sk, token))
		// 2. credentials.NewEnvCredentials() 不用传入任何参数，会从环境变量中读取：VOLCENGINE_ACCESS_KEY、VOLCENGINE_SECRET_KEY、VOLCENGINE_SESSION_TOKEN，生产环境建议使用这个
		// WithCredentials(credentials.NewEnvCredentials())
	sess, err := session.NewSession(config)
	if err != nil {
		panic(err)
	}
}
```

### AssumeRole

动态访问凭证信息，支持动态刷新，在 STS 临时 Token 过期前 60 秒会进行自动刷新，避免临界时间点 Token 过期。

> ⚠️ **注意事项**
>
> 1. 最小权限：仅授予调用方访问所需资源的最小权限，避免使用 * 通配符授予全资源、全操作权限。
> 2. 设置合理的有效期: 请根据实际情况设置合理有效期，越短越安全，最长不能超过12小时。
> 3. 细粒度角色: 角色应绑定精细的访问控制策略，仅允许访问特定服务、资源、操作，防止角色滥用。

#### 方式一：使用 WithOptions（推荐）

```go
package main

import (
	"os"

	"github.com/volcengine/volcengine-go-sdk/volcengine"
	"github.com/volcengine/volcengine-go-sdk/volcengine/credentials"
	"github.com/volcengine/volcengine-go-sdk/volcengine/session"
)

func main() {
	config := volcengine.NewConfig().
		WithRegion("cn-beijing").
		WithCredentials(credentials.NewStsCredentialsWithOptions(
			os.Getenv("VOLCENGINE_ACCESS_KEY"), // 子账号AK（必填）
			os.Getenv("VOLCENGINE_SECRET_KEY"), // 子账号SK（必填）
			"RoleName",                         // 扮演角色名称（必填）
			"123456",                           // 被扮演的主账号ID（必填）
			// 以下为可选配置，不传则使用默认值
			// func(o *credentials.StsAssumeRoleOptions) {
			//     o.Host = "open.volcengineapi.com" // STS 域名
			//     o.Region = "cn-beijing"           // STS region
			//     o.Schema = "https"                // STS schema
			//     o.Timeout = 5 * time.Second       // 请求超时时间
			//     o.DurationSeconds = 900           // 临时凭证有效期（秒），默认 3600
			//     o.Policy = `{"Statement":[...]}`  // session policy JSON
			//     o.MaxRetries = 3                   // 重试次数；0 或负数回退到 DefaultRetryerMaxNumRetries（默认 3）
			//     o.RetryInterval = 1 * time.Second // 重试间隔；<= 0 回退到 1s
			//     o.ProxyURL = "http://user:pass@10.0.0.1:8080" // 访问 STS 的正向代理，格式 scheme://[user:password@]host:port；留空保留原 Transport 的代理行为
			//     o.CAFile = "/path/to/ca.pem"      // 自定义 CA 证书（PEM），用于校验 STS 服务端证书；留空保留原 Transport 的根证书配置
			//     o.InsecureSkipVerify = false      // 传 true 才会跳过 STS TLS 证书校验（默认 false），仅限联调（自签证书 / 代理拦截），生产禁用
			// },
		))

	sess, err := session.NewSession(config)
	if err != nil {
		panic(err)
	}
}
```

#### 方式二：使用 StsValue 结构体

```go
func main() {
	ak, sk, region := "Your AK", "Your SK", "cn-beijing"
	config := volcengine.NewConfig().
		WithRegion(region).
		WithCredentials(credentials.NewStsCredentials(credentials.StsValue{
			AccessKey:       ak,              // 子账号AK,最好从环境变量获取：os.Getenv("VOLCENGINE_ACCESS_KEY")
			SecurityKey:     sk,              // 子账号SK，最好从环境变量获取：os.Getenv("VOLCENGINE_SECRET_KEY")
			RoleName:        "RoleName",      // 扮演角色名称
			Host:            "Host",          // 请求的sts域名
			Region:          "Region",        // 请求sts的region信息
			AccountId:       "123456",        // 被扮演的主账号ID，即角色所属的主账号ID
			Schema:          "Schema",        // 请求sts的schema信息
			Timeout:         5 * time.Second, // 请求sts的超时时间
			DurationSeconds: 900,             // STS临时凭证过期时长，单位为秒
			// Policy: 可选的 session policy JSON，用于进一步收窄临时凭证的权限，例如：`{"Statement":[{"Effect":"Allow","Action":["vpc:DescribeVpcs"],"Resource":["*"]}]}`,
			MaxRetries:    3,                 // 可选：AssumeRole 失败时的额外重试次数；0 或负数回退到 DefaultRetryerMaxNumRetries（默认 3）
			RetryInterval: 1 * time.Second,   // 可选：重试间隔；<= 0 时回退到 1s
			// ProxyURL:           "http://user:pass@10.0.0.1:8080", // 可选：访问 STS 的正向代理，格式 scheme://[user:password@]host:port；留空保留原 Transport 的代理行为
			// CAFile:             "/path/to/ca.pem",                // 可选：自定义 CA 证书（PEM），用于校验 STS 服务端证书；留空保留原 Transport 的根证书配置
			// InsecureSkipVerify: false,                            // 可选：传 true 才会跳过 STS TLS 证书校验（默认 false），仅限联调（自签证书 / 代理拦截），生产禁用
		}))

	sess, err := session.NewSession(config)
	if err != nil {
		panic(err)
	}
}
```

### AssumeRoleOIDC

STS AssumeRoleOIDC（Security Token Service）是火山引擎提供的临时访问凭证机制。开发者通过oidc_token在服务端调用 STS 接口获取临时凭证（临时 AK、SK 和 Token），有效期可配置，适用于安全要求较高的场景。

> ⚠️ **注意事项**
>
> 1. 最小权限：仅授予调用方访问所需资源的最小权限，避免使用 * 通配符授予全资源、全操作权限。
> 2. 设置合理的有效期: 请根据实际情况设置合理有效期，越短越安全，建议不要超过1小时。
> 3. Go SDK 中 OIDC Token 需要存储在文件中。

#### 方式一：使用 WithOptions（推荐）

```go
func main() {
	p := credentials.NewOIDCCredentialsProviderWithOptions(
		"/path/to/oidc_token_file", // OIDC Token 文件路径（必填）
		"Your Role Trn",            // 角色 TRN（必填）
		func(o *credentials.OIDCProviderOptions) {
			// o.RoleSessionName = ""                         // env: VOLCENGINE_OIDC_ROLE_SESSION_NAME（可选）
			// o.Policy = ""                                  // env: VOLCENGINE_OIDC_ROLE_POLICY（可选）
			// o.Endpoint = ""                                // env: VOLCENGINE_OIDC_STS_ENDPOINT（可选）
			// o.DurationSeconds = 3600                       // 有效期，默认 3600
			// o.MaxRetries = volcengine.Int(3)               // 可选：失败时额外重试次数；nil 默认 3，0 表示关闭重试
			// o.RetryInterval = 1 * time.Second              // 可选：重试间隔；<= 0 时回退到 1s
			// o.ProxyURL = "http://user:pass@10.0.0.1:8080"  // 可选：访问 STS 的正向代理，格式 scheme://[user:password@]host:port；留空保留原 Transport 的代理行为
			// o.CAFile = "/path/to/ca.pem"                   // 可选：自定义 CA 证书（PEM），用于校验 STS 服务端证书；留空保留原 Transport 的根证书配置
			// o.InsecureSkipVerify = false                   // 可选：传 true 才会跳过 STS TLS 证书校验（默认 false），仅限联调，生产禁用
		},
	)

	config := volcengine.NewConfig().
		WithRegion("cn-beijing").
		WithCredentials(credentials.NewCredentials(p))

	sess, err := session.NewSession(config)
	if err != nil {
		panic(err)
	}

	svc := vpc.New(sess)
	resp, err := svc.DescribeVpcs(&vpc.DescribeVpcsInput{})
	if err != nil {
		panic(err)
	}
	fmt.Println(resp)
}
```

> 提示：`credentials.NewOIDCCredentialsProviderFromEnv()` 可从环境变量直接构造，无需传入任何参数。

#### 方式二：使用结构体字面量

```go
func main() {
	p := &credentials.OIDCCredentialsProvider{
		OIDCTokenFilePath: "/path/to/oidc_token_file", // env: VOLCENGINE_OIDC_TOKEN_FILE（必填）
		RoleTrn:           "Your Role Trn",            // env: VOLCENGINE_OIDC_ROLE_TRN（必填）
		RoleSessionName:   "",                         // env: VOLCENGINE_OIDC_ROLE_SESSION_NAME（可选）
		Policy:            "",                         // env: VOLCENGINE_OIDC_ROLE_POLICY（可选）
		Endpoint:          "",                         // env: VOLCENGINE_OIDC_STS_ENDPOINT（可选）
		DurationSeconds:   3600,                       // 有效期
		MaxRetries:        volcengine.Int(3),          // 可选：失败时额外重试次数；nil 默认 3，0 表示关闭重试
		RetryInterval:     1 * time.Second,            // 可选：重试间隔；<= 0 时回退到 1s
		// ProxyURL:           "http://user:pass@10.0.0.1:8080", // 可选：访问 STS 的正向代理，格式 scheme://[user:password@]host:port；留空保留原 Transport 的代理行为
		// CAFile:             "/path/to/ca.pem",                // 可选：自定义 CA 证书（PEM），用于校验 STS 服务端证书；留空保留原 Transport 的根证书配置
		// InsecureSkipVerify: false,                            // 可选：传 true 才会跳过 STS TLS 证书校验（默认 false），仅限联调，生产禁用
	}

	config := volcengine.NewConfig().
		WithRegion("cn-beijing").
		WithCredentials(credentials.NewCredentials(p))

	sess, err := session.NewSession(config)
	if err != nil {
		panic(err)
	}

	svc := vpc.New(sess)
	resp, err := svc.DescribeVpcs(&vpc.DescribeVpcsInput{})
	if err != nil {
		panic(err)
	}
	fmt.Println(resp)
}
```

### AssumeRoleWithSAML

`SAMLCredentialsProvider` 通过 SAML 2.0 IdP 返回的 SAML 断言调用 STS `AssumeRoleWithSAML` 接口换取临时凭证，并在到期前自动刷新。

> ⚠️ **注意事项**
>
> 1. **最小权限原则**：仅授予必要的权限。
> 2. **合理的有效期**：建议不超过 1 小时。
> 3. `SAMLAssertion` 为 IdP 返回的 base64 编码的 SAML Response。

#### 方式一：使用 WithOptions（推荐）

```go
package main

import (
	"github.com/volcengine/volcengine-go-sdk/volcengine"
	"github.com/volcengine/volcengine-go-sdk/volcengine/credentials"
	"github.com/volcengine/volcengine-go-sdk/volcengine/session"
)

func main() {
	p := credentials.NewSAMLCredentialsProviderWithOptions(
		"trn:iam::1234567890:role/saml-role",      // 角色 TRN（必填）
		"trn:iam::1234567890:saml-provider/MyIdp", // SAML 提供者 TRN（必填）
		"BASE64_ENCODED_SAML_RESPONSE_FROM_IDP",   // SAML 断言（必填）
		func(o *credentials.SAMLProviderOptions) {
			// o.DurationSeconds = 3600                                 // 有效期，默认 3600
			// o.MaxRetries = volcengine.Int(3)                         // 可选：失败时额外重试次数；nil 默认 3，0 表示关闭重试
			// o.RetryInterval = 1 * time.Second                        // 可选：重试间隔；<= 0 时回退到 1s
			// o.ProxyURL = "http://user:pass@10.0.0.1:8080"            // 可选：访问 STS 的正向代理，格式 scheme://[user:password@]host:port；留空保留原 Transport 的代理行为
			// o.CAFile = "/path/to/ca.pem"                             // 可选：自定义 CA 证书（PEM），用于校验 STS 服务端证书；留空保留原 Transport 的根证书配置
			// o.InsecureSkipVerify = false                             // 可选：传 true 才会跳过 STS TLS 证书校验（默认 false），仅限联调，生产禁用
		},
	)

	config := volcengine.NewConfig().
		WithRegion("cn-beijing").
		WithCredentials(credentials.NewCredentials(p))

	sess, err := session.NewSession(config)
	if err != nil {
		panic(err)
	}
}
```

#### 方式二：使用便捷构造函数

```go
package main

import (
	"time"

	"github.com/volcengine/volcengine-go-sdk/volcengine"
	"github.com/volcengine/volcengine-go-sdk/volcengine/credentials"
	"github.com/volcengine/volcengine-go-sdk/volcengine/session"
)

func main() {
	p := credentials.NewSAMLCredentialsProvider(
		"trn:iam::1234567890:role/saml-role",      // RoleTrn
		"trn:iam::1234567890:saml-provider/MyIdp", // SAMLProviderTrn
		"BASE64_ENCODED_SAML_RESPONSE_FROM_IDP",   // SAMLAssertion
	)
	p.DurationSeconds = 3600
	p.MaxRetries = volcengine.Int(3)  // 可选：失败时额外重试次数；nil 默认 3，0 表示关闭重试
	p.RetryInterval = 1 * time.Second // 可选：重试间隔；<= 0 时回退到 1s
	// p.ProxyURL = "http://user:pass@10.0.0.1:8080" // 可选：访问 STS 的正向代理，格式 scheme://[user:password@]host:port；留空保留原 Transport 的代理行为
	// p.CAFile = "/path/to/ca.pem"                  // 可选：自定义 CA 证书（PEM），用于校验 STS 服务端证书；留空保留原 Transport 的根证书配置
	// p.InsecureSkipVerify = false                  // 可选：传 true 才会跳过 STS TLS 证书校验（默认 false），仅限联调，生产禁用

	config := volcengine.NewConfig().
		WithRegion("cn-beijing").
		WithCredentials(credentials.NewCredentials(p))

	sess, err := session.NewSession(config)
	if err != nil {
		panic(err)
	}
}
```

### 环境变量凭证提供者

`EnvProvider` 从环境变量中读取凭证。优先级顺序：

- Access Key：`VOLCENGINE_ACCESS_KEY` > `VOLCSTACK_ACCESS_KEY_ID` > `VOLCSTACK_ACCESS_KEY`
- Secret Key：`VOLCENGINE_SECRET_KEY` > `VOLCSTACK_SECRET_ACCESS_KEY` > `VOLCSTACK_SECRET_KEY`
- Session Token：`VOLCENGINE_SESSION_TOKEN` > `VOLCSTACK_SESSION_TOKEN`（可选）

```go
package main

import (
	"github.com/volcengine/volcengine-go-sdk/volcengine"
	"github.com/volcengine/volcengine-go-sdk/volcengine/credentials"
	"github.com/volcengine/volcengine-go-sdk/volcengine/session"
)

func main() {
	config := volcengine.NewConfig().
		WithRegion("cn-beijing").
		WithCredentials(credentials.NewEnvCredentials())

	sess, err := session.NewSession(config)
	if err != nil {
		panic(err)
	}
}
```

### CLI 配置文件凭证提供者

`CliProvider` 从 volcengine-cli 配置文件 (`~/.volcengine/config.json`) 读取凭证。

- 配置文件路径优先级：构造参数 > `VOLCENGINE_CLI_CONFIG_FILE` 环境变量 > `~/.volcengine/config.json`
- Profile 优先级：构造参数 > `VOLCENGINE_PROFILE` > `VOLCSTACK_PROFILE` > 配置中的 `current` > `default`

支持的 Profile 模式（不区分大小写）：

| 模式 | 说明                                                    |
| --- |-------------------------------------------------------|
| `ak` / 空 | 从 profile 中读取静态 AK/SK                                 |
| `sso` | 从 CLI sso 缓存读取 STS 凭证（SDK 默认在内存中刷新 access token；`RefreshCliCredentials` 可刷新并写回缓存） |
| `ramrolearn` | STS AssumeRole（委托给 `StsProvider`）                     |
| `oidc` | STS AssumeRoleWithOIDC（委托给 `OIDCCredentialsProvider`） |
| `ecsrole` | ECS IMDS（委托给 `EcsRoleProvider`）                       |
| `console-login` | 从 CLI console-login 缓存读取 STS 凭证（SDK 默认通过 OAuth `refresh_token` 在内存中刷新；`RefreshCliCredentials` 可刷新并写回缓存） |

```go
package main

import (
	"github.com/volcengine/volcengine-go-sdk/volcengine"
	"github.com/volcengine/volcengine-go-sdk/volcengine/credentials/clicreds"
	"github.com/volcengine/volcengine-go-sdk/volcengine/session"
)

func main() {
	// 使用默认配置路径和 profile
	config := volcengine.NewConfig().
		WithRegion("cn-beijing").
		WithCredentials(clicreds.NewCliCredentials("", ""))

	// 或者指定 profile
	// WithCredentials(clicreds.NewCliCredentials("", "prod"))

	sess, err := session.NewSession(config)
	if err != nil {
		panic(err)
	}
}
```

#### 运行时刷新行为（sso / console-login）

`sso` 与 `console-login` 模式下，SDK 提供两种刷新方式：

- **默认（`NewCliProvider` / `NewCliCredentials` / 默认凭证链）：只在内存中刷新**。
  每次需要续期时，SDK 都会重新读取 `~/.volcengine/login/cache/*.json`
  （console-login）或 `~/.volcengine/sso/cache/*.json`（SSO）；缓存中的
  `access_token` 尚未进入到期窗口（60 秒）时直接使用，否则用缓存中的
  `refresh_token` 调 OAuth `/token` 续期，结果只保存在内存中，不写任何文件。
  SSO 模式续期后再调 Portal `GetRoleCredentials` 获取 STS 三元组。
- **主动刷新（`clicreds.RefreshCliCredentials`）：刷新并写回缓存**。适用于 ve
  及其他接入 CLI 凭证的命令行工具：在每次命令开始时调用，`access_token` 过期
  时续期并写回缓存，后续进程（包括默认方式）直接复用，不必每次都刷新。返回值
  `RefreshResult` 包含凭证以及 `Refreshed`、`Persisted`、`PersistErr`。

主动刷新遵循 ve 与各语言 SDK 共用的共享缓存协议（实现见
[`token_cache_store.go`](https://github.com/volcengine/volcengine-go-sdk/blob/master/volcengine/credentials/clicreds/token_cache_store.go)、
[`refresh.go`](https://github.com/volcengine/volcengine-go-sdk/blob/master/volcengine/credentials/clicreds/refresh.go)）：

- 刷新 OAuth token 不加锁；写回时持有 `<缓存文件>.lock`（以 O_EXCL 原子创建）。
  锁已存在时跳过写回；锁文件超过 10 秒（按修改时间）视为残留，删除后再试一次。
  持锁后重读缓存。
- 缓存已被删除（`ve logout` / `ve sso logout`）则不重建；缓存已被其他进程更新
  则放弃写回。这两种情况下 `Persisted` 为 `false`，`PersistErr` 为 `nil`。
- 写回以磁盘上的最新内容为基底，只覆盖本次更新的字段，保留其他字段，并通过
  临时文件 + rename 原子替换。
- rename 之前再次确认锁文件仍存在且仍属于自己、缓存文件与持锁重读的内容逐字节
  一致；否则（期间发生了 login、logout 或其他写入）删除临时文件并跳过写回（凭证照常
  返回）。这只能缩小、不能完全消除与 login/logout 并发时的窗口：极端时序下，logout
  后缓存可能被写回一次，或一次新的 login 被覆盖；重新执行 `ve logout` / `ve login`
  即可。
- 目录不可写、磁盘已满等写回失败时，`PersistErr` 给出原因；返回的凭证仍然
  可用，缓存文件保持原样，下一个进程会重新刷新。其他进程正在写回时静默跳过。
- 写回是“临时文件 + rename”的整文件原子替换，多个进程并发写入时文件始终
  完整，最后一次替换生效。
- `ve login` / `ve logout` 优先级最高：先删除锁文件，再写入或删除缓存。
- 需要长期复用同一凭证对象（如长时间运行的进程）时，可使用
  `clicreds.NewPersistentCliProvider`，后续到期续期同样会写回缓存。
- SDK 不写 `config.json`；SSO 的角色 STS 只保存在内存中。

两种方式的共同行为：

- **登出**：缓存被删除后，SDK 不会再用内存中的 `refresh_token` 续期；已经取得
  的 STS 在到期前仍可使用。
- **refresh_token 失效**：服务端拒绝 `refresh_token` 时，SDK 报错并提示重跑
  `ve login`（console-login）或 `ve sso login`（SSO）。
- **并发**：进程内加锁串行化刷新。

```go
result, err := clicreds.RefreshCliCredentials("", "") // 默认配置文件；profile 依次取 VOLCENGINE_PROFILE、VOLCSTACK_PROFILE、current、"default"
if err != nil {
	panic(err)
}
if result.PersistErr != nil {
	// 凭证可用，只是未能写回缓存
}
fmt.Println(result.Value.AccessKeyID)
```

### ECS 实例角色凭证提供者

`EcsRoleProvider` 通过 ECS 实例元数据服务 (IMDSv2) 获取临时凭证。

- 角色名优先级：构造参数 > `VOLCENGINE_ECS_METADATA` 环境变量 > 从 IMDS 自动检测
- 禁用开关：`VOLCENGINE_ECS_METADATA_DISABLED=true`
- IMDS 端点：`http://100.96.0.96`（IMDSv2 基于 token 的认证）
- 凭证在过期前自动刷新（5 分钟缓冲窗口）

> ⚠️ **注意事项**
>
> 1. 仅在绑定了 IAM 角色的 ECS 实例上可用。
> 2. 自动检测会查询 IMDS 角色列表并使用找到的第一个角色。

#### 方式一：使用 WithOptions（推荐，支持自定义重试等配置）

```go
package main

import (
	"github.com/volcengine/volcengine-go-sdk/volcengine"
	"github.com/volcengine/volcengine-go-sdk/volcengine/credentials"
	"github.com/volcengine/volcengine-go-sdk/volcengine/session"
)

func main() {
	p := credentials.NewEcsRoleProviderWithOptions(
		"your-ecs-role-name", // 角色名（为空时从 IMDS 自动检测）
		func(o *credentials.EcsRoleProviderOptions) {
			// o.MaxRetries = volcengine.Int(3)                // 可选：失败时额外重试次数；nil 默认 3，0 表示关闭重试
			// o.RetryInterval = 1 * time.Second               // 可选：重试间隔；<= 0 时回退到 1s
		},
	)

	config := volcengine.NewConfig().
		WithRegion("cn-beijing").
		WithCredentials(credentials.NewCredentials(p))

	sess, err := session.NewSession(config)
	if err != nil {
		panic(err)
	}
}
```

#### 方式二：使用便捷构造函数

```go
package main

import (
	"github.com/volcengine/volcengine-go-sdk/volcengine"
	"github.com/volcengine/volcengine-go-sdk/volcengine/credentials"
	"github.com/volcengine/volcengine-go-sdk/volcengine/session"
)

func main() {
	// 显式指定角色名
	config := volcengine.NewConfig().
		WithRegion("cn-beijing").
		WithCredentials(credentials.NewEcsRoleCredentials("your-ecs-role-name"))

	// 或者从 IMDS 自动检测角色名
	// WithCredentials(credentials.NewEcsRoleCredentials(""))

	sess, err := session.NewSession(config)
	if err != nil {
		panic(err)
	}
}
```

### 默认凭证提供者（凭证链）

当未显式配置凭证时，SDK 会自动使用 `DefaultCredentialProvider` —— 一个 4 步凭证链，按顺序尝试每个提供者，直到成功：

1. **EnvProvider** — 环境变量（`VOLCENGINE_ACCESS_KEY` / `VOLCSTACK_ACCESS_KEY_ID`）
2. **OIDCCredentialsProvider** — 从环境变量读取 OIDC（`VOLCENGINE_OIDC_TOKEN_FILE`、`VOLCENGINE_OIDC_ROLE_TRN`）
3. **CliProvider** — CLI 配置文件（`~/.volcengine/config.json`）
4. **EcsRoleProvider** — ECS IMDS（实例元数据）

默认启用 `reuseLastProviderEnabled=true`：首次成功解析后，后续调用复用缓存的提供者以提升性能，仅在缓存提供者失败时才回退到完整链遍历。

**隐式使用**（不配置凭证 —— SDK 自动使用默认凭证链）：

```go
package main

import (
	"github.com/volcengine/volcengine-go-sdk/volcengine"
	"github.com/volcengine/volcengine-go-sdk/volcengine/session"
)

func main() {
	// 不设置 WithCredentials —— SDK 自动使用 DefaultCredentialProvider
	config := volcengine.NewConfig().
		WithRegion("cn-beijing")

	sess, err := session.NewSession(config)
	if err != nil {
		panic(err)
	}
}
```

**显式使用**（自定义默认凭证链，例如指定 ECS 角色名）：

```go
package main

import (
	"github.com/volcengine/volcengine-go-sdk/volcengine"
	"github.com/volcengine/volcengine-go-sdk/volcengine/credentials"
	"github.com/volcengine/volcengine-go-sdk/volcengine/defaults"
	"github.com/volcengine/volcengine-go-sdk/volcengine/session"
)

func main() {
	config := volcengine.NewConfig().
		WithRegion("cn-beijing").
		WithCredentials(defaults.NewDefaultCredentialProvider(
			func(o *credentials.DefaultCredentialProviderOptions) {
				o.RoleName = "my-ecs-role"
			},
		))

	sess, err := session.NewSession(config)
	if err != nil {
		panic(err)
	}
}
```

### CLI profile 或默认凭证链

`defaults.NewCliOrDefaultCredentials` 按与 `ve` 相同的规则选择凭证：选中了 CLI profile 时使用该 profile，否则回落到默认凭证链。适用于需要与 `ve` 行为一致的工具（例如支持 `--profile` 参数的命令行工具）。

选择顺序：

1. 选项中的 `Profile`（去除首尾空白）。该 profile 必须存在于配置文件中，否则返回错误 `profile "<name>" not found`。`Source` 为 `explicit`。
2. 否则依次取配置中的 `current`、环境变量 `VOLCENGINE_PROFILE`、`VOLCSTACK_PROFILE`（`current` 优先于环境变量），只使用第一个非空的名称；`Source` 分别为 `current`、`env:VOLCENGINE_PROFILE`、`env:VOLCSTACK_PROFILE`。该 profile 不存在时不选中任何 profile，也不报错。
3. 选中 profile 时，以显式传入的 profile 名创建 `CliProvider`，环境变量（`VOLCENGINE_PROFILE`、`VOLCENGINE_ACCESS_KEY` 等）不会覆盖该 profile。
4. 未选中 profile 时：`VOLCENGINE_DISABLE_DEFAULT_CREDENTIALS` 的值恰好为 `true` 则返回错误；否则使用 `defaults.NewDefaultCredentialProvider()`（`DefaultChain` 为 `true`，`Source` 为 `default-chain`）。

配置文件依次取 `ConfigPath`、环境变量 `VOLCENGINE_CLI_CONFIG_FILE`、`~/.volcengine/config.json`。配置文件不存在、无法读取、为空或 JSON 格式错误时，按没有任何 profile 处理，与 `ve` 一致。设置 `SelectionConfigPath` 时改为从该文件选择 profile，`CliProvider` 仍使用 `ConfigPath`（为空时按上述默认规则解析）；`ve` 以此从自己的 `~/.volcengine/config.json` 选择 profile。

`Persist: true` 使用 `clicreds.NewPersistentCliProvider`，`console-login` / `sso` profile 刷新后会把 token 写回共享缓存（见[运行时刷新行为](#运行时刷新行为sso--console-login)），仅建议命令行工具使用；默认值 `false` 只在内存中刷新。`defaults.SelectCliProfile` 返回相同的选择结果，但不创建 provider，也不检查 `VOLCENGINE_DISABLE_DEFAULT_CREDENTIALS`。

```go
package main

import (
	"fmt"

	"github.com/volcengine/volcengine-go-sdk/volcengine"
	"github.com/volcengine/volcengine-go-sdk/volcengine/defaults"
	"github.com/volcengine/volcengine-go-sdk/volcengine/session"
)

func main() {
	creds, sel, err := defaults.NewCliOrDefaultCredentials(defaults.CliOrDefaultOptions{
		Profile: "", // 例如 --profile 参数的值；为空时按 current / 环境变量 / 默认凭证链选择
	})
	if err != nil {
		panic(err)
	}
	fmt.Println(sel.ProfileName, sel.Source, sel.DefaultChain)

	config := volcengine.NewConfig().
		WithRegion("cn-beijing").
		WithCredentials(creds)
	sess, err := session.NewSession(config)
	if err != nil {
		panic(err)
	}
	_ = sess
}
```

### 共享凭据文件（已废弃 · Deprecated）

> ⚠️ **该方式已废弃，仅保留向后兼容，未来版本可能移除。** 新代码请改用以下任一推荐方式：
> 1. **环境变量**：`VOLCENGINE_ACCESS_KEY` / `VOLCENGINE_SECRET_KEY`（见 [EnvironmentVariables-zh.md](EnvironmentVariables-zh.md)）
> 2. **CLI 配置文件**：`~/.volcengine/config.json`（参见上文 *CLI 配置文件凭证提供者*）
> 3. **默认凭证链**：不显式配置时由 SDK 自动发现（参见上文 *默认凭证提供者*）

`~/.volcengine/credentials` 共享凭据文件（INI 格式，AWS 风格）继续支持，路径与字段语义未变。在新的默认凭证链中，该文件不再作为独立 provider 出现，而是由 `session` 层的 `sharedConfig` 解析路径处理——老用户的代码无需任何改动即可继续使用。

注意：本文件与 CLI 凭证文件 `~/.volcengine/config.json`（JSON 格式，由 volcengine-cli 写入）**是两套独立体系**。

```ini
# ~/.volcengine/credentials
[default]
volcstack_access_key_id = AK_DEFAULT
volcstack_secret_access_key = SK_DEFAULT

[prod]
volcstack_access_key_id = AK_PROD
volcstack_secret_access_key = SK_PROD
```

```go
package main

import (
	"github.com/volcengine/volcengine-go-sdk/volcengine/session"
)

func main() {
	// 显式选择 [prod] profile
	sess, err := session.NewSessionWithOptions(session.Options{
		Profile: "prod",
	})
	if err != nil {
		panic(err)
	}
}
```

加载行为：

- 不传 `Options.Profile` 时，若该文件存在且有可用 profile，会被自动加载（与 master 行为一致）；找不到则继续走默认凭证链兜底。
- 显式传 `Options{Profile: "prod"}` 但文件中找不到 `prod` section → `creds.Get()` 返回 `failed to load profile, prod.`，**不会**静默回落到默认凭证链，避免误用其他身份。

---

[← 概览](0-Overview-zh.md) | 访问凭据[(English)](1-Credentials.md) | [Endpoint 配置 →](2-Endpoint-zh.md)
