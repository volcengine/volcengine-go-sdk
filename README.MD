中文 | [English](README.EN.MD)

### Volcengine SDK for Go

> 火山引擎统一 Go SDK（`volcengine-go-sdk`），基于 OpenAPI 生成、覆盖 136 个云服务。**Go 新项目请优先使用本 module**；旧体系 `volc-sdk-golang` 继续维护，供存量集成沿用。TOS 等未覆盖产品请使用对应产品专属 SDK。
>
> - 当前版本：v1.2.64（见 [GitHub Releases](https://github.com/volcengine/volcengine-go-sdk/releases)）
> - 安装：`go get github.com/volcengine/volcengine-go-sdk`
> - 官方文档：[SDK 接入文档（中文）](./docs/0-Overview-zh.md) | [English](./docs/0-Overview.md)

####  概述
1. 火山引擎-云计算-Go语言SDK
2. Go版本最低1.14+，如使用方舟服务(service/arkruntime)，需要使用go1.18+
3. service目录下的文件请不要修改，都是由代码生成器自动生成
4. 建议使用go mod方式进行依赖管理

SDK 详细使用文档（凭证配置、Endpoint、Transport、超时、重试、异常处理、Debug）请参考：[SDK 接入文档](./docs/0-Overview-zh.md)

#### Endpoint设置

如果您要自定义SDK的Endpoint，可以按照以下示例代码设置：
```go
config = volcengine.NewConfig().
		WithCredentials(credentials.NewStaticCredentials(ak, sk, "")).
		WithRegion(region).WithEndpoint("ecs.cn-beijing-autodriving.volcengineapi.com")
```

火山引擎标准的Endpoint规则说明：

| Regional 服务                                                                                                                          | Global 服务                                                                        |
|--------------------------------------------------------------------------------------------------------------------------------------|----------------------------------------------------------------------------------|
| `{service}.{region}.volcengineapi.com` <br> 例如：云服务ecs在cn-beijing-autodriving Region域名为： `ecs.cn-beijing-autodriving.volcengineapi.com` | `{service}.volcengineapi.com` <br> 例如：访问控制iam为Global服务，域名为：`iam.volcengineapi.com` |

注：

- Service中存在_符号时，Endpoint时需转为-符号。存在大写字母时需转成小写。


#### 代码示例
代码示例在example目录下

```go
package main

import (
	"fmt"

	"github.com/volcengine/volcengine-go-sdk/service/vpc"
	"github.com/volcengine/volcengine-go-sdk/volcengine"
	"github.com/volcengine/volcengine-go-sdk/volcengine/credentials"
	"github.com/volcengine/volcengine-go-sdk/volcengine/session"
)

func main() {
	var (
		ak     string
		sk     string
		region string
		config *volcengine.Config
		sess   *session.Session
		client *vpc.VPC
		resp   *vpc.DescribeVpcsOutput
		err    error
	)
	ak = "your ak"
	sk = "your sk"
	region = "cn-beijing"
	config = volcengine.NewConfig().
		WithCredentials(credentials.NewStaticCredentials(ak, sk, "")).
		WithRegion(region)

	sess, err = session.NewSession(config)
	if err != nil {
		panic(err)
	}

	client = vpc.New(sess)

	resp, err = client.DescribeVpcs(&vpc.DescribeVpcsInput{
		PageNumber: volcengine.Int64(1),
		PageSize:   volcengine.Int64(10),
	})

	if err != nil {
		panic(err)
	}

	fmt.Println(&resp)

}
```


## Security and privacy
This project takes security seriously.
For vulnerability reporting and supported versions, see [SECURITY.md](SECURITY.md)
