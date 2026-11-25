package llmshield

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	purl "net/url"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	aicc "github.com/volcengine/volcengine-go-sdk/service/llmshield/aicc"
)

// 客户端初始化选项 Key
const (
	OptionEnableAicc = "EnableAicc"
	OptionLogLevel   = "LogLevel"
	OptionProxyAddr  = "ProxyAddr"
	OptionConnMax    = "ConnMax"
	OptionTimeout    = "Timeout"
	OptionRewriteUrl = "RewriteUrl"
)

// New 创建一个新的客户端实例
func New(url string, ak string, sk string, region string, timeout time.Duration) *Client {
	return &Client{
		url: url,
		httpClient: &http.Client{
			Timeout: timeout,
		},
		ak:     ak,
		sk:     sk,
		region: region,
	}
}

func NewAdvanced(url string, ak string, sk string, region string, timeout time.Duration, proxyAddr string, connMax int) *Client {
	transport := &http.Transport{}

	if len(proxyAddr) > 0 {
		proxyHandler, err := purl.Parse(proxyAddr)
		if err != nil {
			fmt.Printf("NewProxy Parse proxy addr error:%v\n", err)
			return nil
		}

		transport.Proxy = http.ProxyURL(proxyHandler)
	}

	// 设置最大连接数
	if connMax > 0 {
		transport.MaxIdleConns = connMax
		transport.MaxConnsPerHost = connMax
		transport.MaxIdleConnsPerHost = connMax
	}

	return &Client{
		url: url,
		httpClient: &http.Client{
			Transport: transport,
			Timeout:   timeout,
		},
		ak:     ak,
		sk:     sk,
		region: region,
	}
}

// NewWithOptions 创建一个新的客户端实例，支持通过 options 配置额外能力（如 AICC、代理、连接池、超时）
// 类似 Python SDK 的 ClientV2.__init__ 方法
// options 支持的键：
//   - OptionEnableAicc (bool): 是否启用 AICC 加密能力
//   - OptionLogLevel (string): AICC 日志级别，默认为 "ERROR"
//   - OptionProxyAddr (string): 代理地址，如 "http://proxy.example.com:8080"
//   - OptionConnMax (int): 最大连接数，设置后会同时设置 MaxIdleConns、MaxConnsPerHost、MaxIdleConnsPerHost
//   - OptionTimeout (time.Duration): HTTP 客户端超时时间，默认为 0（不超时）
func NewWithOptions(url string, ak string, sk string, region string, options map[string]interface{}) (*Client, error) {
	transport := &http.Transport{}
	hasTransport := false
	timeout := time.Duration(0)

	if options != nil {
		// 配置代理
		if proxyAddr, ok := options[OptionProxyAddr].(string); ok && proxyAddr != "" {
			proxyHandler, err := purl.Parse(proxyAddr)
			if err != nil {
				return nil, fmt.Errorf("NewWithOptions Parse proxy addr error: %w", err)
			}
			transport.Proxy = http.ProxyURL(proxyHandler)
			hasTransport = true
		}

		// 配置最大连接数
		if connMax, ok := options[OptionConnMax].(int); ok && connMax > 0 {
			transport.MaxIdleConns = connMax
			transport.MaxConnsPerHost = connMax
			transport.MaxIdleConnsPerHost = connMax
			hasTransport = true
		}

		// 配置超时时间
		if t, ok := options[OptionTimeout].(time.Duration); ok {
			timeout = t
		}
	}

	var rewriteUrl string
	if options != nil {
		if ru, ok := options[OptionRewriteUrl].(string); ok && ru != "" {
			rewriteUrl = ru
		}
	}

	httpClient := &http.Client{
		Timeout: timeout,
	}
	if hasTransport {
		httpClient.Transport = transport
	}

	client := &Client{
		url:        url,
		rewriteUrl: rewriteUrl,
		httpClient: httpClient,
		ak:         ak,
		sk:         sk,
		region:     region,
	}

	if options != nil {
		if enableAicc, ok := options[OptionEnableAicc].(bool); ok && enableAicc {
			logLevel := "ERROR"
			if ll, ok := options[OptionLogLevel].(string); ok && ll != "" {
				logLevel = ll
			}
			os.Setenv("LOG_LEVEL", logLevel)
			if err := client.SetAiccInit(); err != nil {
				return nil, fmt.Errorf("AICC 初始化失败: %w", err)
			}
		}
	}

	return client, nil
}

func SetServiceDev(IsDev bool) {
	if IsDev {
		Service = ServiceCodeDev
	} else {
		Service = ServiceCodeOnline
	}
}

func GetServiceCode() string {
	return Service
}

// fetchAiccModuleConf 请求 AiccModuleConf 接口，获取 AICC 模块配置
// 返回 (aiccTopAddr, serAccID, serPolicyID, serServiceName, error)
func (c *Client) fetchAiccModuleConf() (string, string, string, string, string, error) {
	path := "/ctrl/aicc_module_conf"
	action := "AiccModuleConf"
	version := "2025-08-31"

	postBody := map[string]interface{}{"Version": 100}
	requestBody, err := json.Marshal(postBody)
	if err != nil {
		return "", "", "", "", "", fmt.Errorf("failed to marshal AiccModuleConf request: %w", err)
	}

	req, err := http.NewRequest("POST", c.url+path, bytes.NewBuffer(requestBody))
	if err != nil {
		return "", "", "", "", "", fmt.Errorf("failed to create AiccModuleConf request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	queries := req.URL.Query()
	queries.Set("Action", action)
	queries.Set("Version", version)
	req.URL.RawQuery = queries.Encode()

	if err := c.DoRequestSign(req, requestBody); err != nil {
		return "", "", "", "", "", fmt.Errorf("failed to sign AiccModuleConf request: %w", err)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", "", "", "", "", fmt.Errorf("failed to send AiccModuleConf request: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", "", "", "", "", fmt.Errorf("failed to read AiccModuleConf response: %w", err)
	}

	var respJSON struct {
		Result struct {
			PccUrl     string `json:"PccUrl"`
			AccID      string `json:"AccID"`
			ServerID   string `json:"ServerID"`
			ServerName string `json:"ServerName"`
			TrnInfo    string `json:"TrnInfo"`
		} `json:"Result"`
	}
	if err := json.Unmarshal(respBody, &respJSON); err != nil {
		return "", "", "", "", "", fmt.Errorf("AiccModuleConf 响应解析失败: %w", err)
	}

	aiccTopAddr := respJSON.Result.PccUrl
	serAccID := respJSON.Result.AccID
	serPolicyID := respJSON.Result.ServerID
	serServiceName := respJSON.Result.ServerName
	serTrnInfo := respJSON.Result.TrnInfo

	if aiccTopAddr == "" || serAccID == "" || serPolicyID == "" || serServiceName == "" || serTrnInfo == "" {
		return "", "", "", "", "", fmt.Errorf("AiccModuleConf 响应缺少必要字段: %s", string(respBody))
	}

	return aiccTopAddr, serAccID, serPolicyID, serServiceName, serTrnInfo, nil
}

// SetAiccInit 初始化 AICC Client.
// AICC 属于可选能力，外部需要使用 AICC 能力时，请显式调用本方法。
func (c *Client) SetAiccInit() error {
	aiccTopAddr, serAccID, serPolicyID, serServiceName, serTrnInfo, err := c.fetchAiccModuleConf()
	if err != nil {
		return err
	}
	// fmt.Printf("AiccList %s, %s, %s, %s, %s\n", aiccTopAddr, serAccID, serPolicyID, serServiceName, serTrnInfo)

	aiccRfTick := float64(1800)
	aiccSerAddr := c.url

	byteTopInfo := fmt.Sprintf(
		`{"url": "%s","url_rewrite": "%s", "ak": "%s", "sk": "%s", "target_uid": "%s", "aicc_saas_trn": "trn:iam::%s:role/%s", "service": "pcc"}`,
		aiccTopAddr, aiccSerAddr, c.ak, c.sk, serAccID, serAccID, serTrnInfo,
	)

	aiccConfJSON, err := json.Marshal(map[string]interface{}{
		"ra_url":             aiccSerAddr,
		"attest_interval":    aiccRfTick,
		"ra_uid":             serAccID,
		"ra_policy_id":       serPolicyID,
		"ra_service_name":    serServiceName,
		"bytedance_top_info": byteTopInfo,
	})
	if err != nil {
		return fmt.Errorf("AICC 配置序列化失败: %w", err)
	}

	cliCfg, err := aicc.ClientConfigFromJson(string(aiccConfJSON))
	if err != nil {
		return fmt.Errorf("AICC 配置构造失败: %w", err)
	}
	c.aiccClient = aicc.NewClient(cliCfg)
	if c.aiccClient == nil {
		return fmt.Errorf("AICC客户端初始化失败")
	}

	err = c.aiccClient.AttestServer()
	if err != nil {
		fmt.Printf("AttestServer init error:%v.\n", err)
	}

	return err
}

func (c *Client) requireAiccClient() (*aicc.Client, error) {
	if c.aiccClient == nil {
		return nil, fmt.Errorf("AICC Client 未初始化，请先调用 Client.SetAiccInit()")
	}

	return c.aiccClient, nil
}

// Encrypt 使用 AICC Client 加密请求数据，返回信封加密字符串
func (c *Client) Encrypt(plaintext string) (string, error) {
	cli, err := c.requireAiccClient()
	if err != nil {
		return "", err
	}
	return cli.EncryptString(plaintext)
}

// EncryptWithResponse 使用 AICC Client 加密请求数据，并返回用于解密响应的 ResponseKey
func (c *Client) EncryptWithResponse(plaintext string) (string, *aicc.ResponseKey, error) {
	cli, err := c.requireAiccClient()
	if err != nil {
		return "", nil, err
	}
	result, err := cli.EncryptStringWithResponse(plaintext)
	if err != nil {
		return "", nil, err
	}
	return result.Ciphertext, &result.ResponseKey, nil
}

// DecryptResponse 使用 EncryptWithResponse 返回的 responseKey 解密服务端响应
func (c *Client) DecryptResponse(responseKey *aicc.ResponseKey, response []byte) ([]byte, error) {
	if responseKey == nil {
		return nil, fmt.Errorf("response_key 不能为空")
	}
	return responseKey.DecryptBytesString(string(response))
}

// Moderate 方法，根据传入的 Request 结构体反序列成 JSON 并发送请求，读取响应并转化为 Response 结构体
func (c *Client) Moderate(request *ModerateV2Request) (*ModerateV2Response, error) {
	if request == nil {
		request = &ModerateV2Request{
			Message: nil,
			Scene:   "",
		}
	}
	// 将请求结构体序列化为 JSON
	requestBody, err := json.Marshal(request)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request: %w", err)
	}

	// 创建 HTTP 请求
	req, err := http.NewRequest("POST", c.url+"/v2/moderate", bytes.NewBuffer(requestBody))
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	queries := req.URL.Query()
	queries.Set("Action", "Moderate")
	queries.Set("Version", Version)
	// 将修改后的参数重新赋值给URL
	req.URL.RawQuery = queries.Encode()
	// 发送 HTTP 请求
	//req.Header.Set("x-api-key", c.api_key)
	c.DoRequestSign(req, requestBody)

	// 若已初始化 AICC Client，则对请求体加密，并替换请求 body
	var encReqKey *aicc.ResponseKey
	if c.aiccClient != nil {
		encBody, key, encErr := c.EncryptWithResponse(string(requestBody))
		if encErr != nil {
			return nil, fmt.Errorf("failed to encrypt request: %w", encErr)
		}
		encReqKey = key
		encBytes := []byte(encBody)
		req.Body = io.NopCloser(bytes.NewBuffer(encBytes))
		req.ContentLength = int64(len(encBytes))
	}

	// 4. 打印请求，发起请求
	//requestRaw, err := httputil.DumpRequest(req, true)
	//if err != nil {
	//	return nil, fmt.Errorf("dump request err: %w", err)
	//}
	//log.Printf("request:\n%s\n", string(requestRaw))
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	// 读取响应体
	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response body: %w", err)
	}

	// 若有响应密钥则解密响应
	if encReqKey != nil {
		decrypted, decErr := c.DecryptResponse(encReqKey, responseBody)
		if decErr != nil {
			return nil, fmt.Errorf("failed to decrypt response: %w", decErr)
		}
		responseBody = decrypted
	}

	response := &ModerateV2Response{}
	err = json.Unmarshal(responseBody, &response)
	if err != nil {
		return nil, fmt.Errorf("failed to Unmarshal response body: %w", err)
	}
	response.ResponseMetadata.HTTPCode = resp.StatusCode
	return response, nil
}

// ModerateStreamOld 方法，根据传入的 Request 结构体反序列成 JSON 并发送请求，读取响应并转化为 Response 结构体
func (c *Client) ModerateStreamOld(request *ModerateV2Request, session *ModerateV2StreamSession) (*ModerateV2Response, error) {
	if request == nil {
		request = &ModerateV2Request{}
	}
	if request.UseStream == 0 || session == nil {
		return nil, fmt.Errorf("useStream cannot 0 ,session cannot be null")
	}
	if request.Message == nil {
		return nil, fmt.Errorf("message cannot be null")
	}

	debugLogModerateStreamMessage(session.Debug, "current_increment", request.Message)

	if session.Request == nil {
		session.Request = &ModerateV2Request{
			Message: &MessageV2{
				Role:        request.Message.Role,
				Content:     request.Message.Content,
				ContentType: request.Message.ContentType,
			},
			Scene:     request.Scene,
			History:   request.History,
			UseStream: request.UseStream,
		}
	} else {
		session.Request.Message.Content += request.Message.Content
		session.Request.UseStream = request.UseStream
	}

	session.StreamSendLen += int64(len(request.Message.Content))
	if session.useFixedSendWindow() && session.SendWindowBytes <= 0 {
		session.SendWindowBytes = LLM_STREAM_SEND_BASE_WINDOW_V2
	}

	if session.isNeedSend() != true {
		debugLogModerateStreamResult(session.Debug, "returned_incremental", nil)
		if session.useNilOnNotSend() {
			return nil, nil
		}
		return session.DefaultBody, nil
	}
	session.StreamSendLen = 0
	if !session.useFixedSendWindow() && session.currentSendWindow > 0 {
		session.currentSendWindow = session.currentSendWindow * LLM_STREAM_SEND_EXPONENT_V2
	}

	debugLogModerateStreamMessage(session.Debug, "actual_submit", session.Request.Message)

	// 将请求结构体序列化为 JSON
	requestBody, err := json.Marshal(session.Request)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request: %w", err)
	}

	// 创建 HTTP 请求
	req, err := http.NewRequest("POST", c.url+"/v2/moderate", bytes.NewBuffer(requestBody))

	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	queries := req.URL.Query()
	queries.Set("Action", "Moderate")
	queries.Set("Version", Version)
	// 发送 HTTP 请求
	//req.Header.Set("x-api-key", c.api_key)
	req.URL.RawQuery = queries.Encode()
	c.DoRequestSign(req, requestBody)

	// 发送 HTTP 请求
	//req.Header.Set("x-api-key", c.api_key)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	// 读取响应体
	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response body: %w", err)
	}
	response := &ModerateV2Response{}
	err = json.Unmarshal(responseBody, &response)
	response.ResponseMetadata.HTTPCode = resp.StatusCode
	if err != nil {
		return nil, fmt.Errorf("failed to Unmarshal response body: %w", err)
	}

	if session.Request.MsgID == "" {
		session.Request.MsgID = response.Result.MsgID
	}
	debugLogModerateStreamResult(session.Debug, "current_response", response)
	if session.useIncrementalReturn() {
		response, err = trimModerateStreamReplacement(
			response,
			session,
			request.UseStream == 2,
		)
		if err != nil {
			return nil, err
		}
	}
	debugLogModerateStreamResult(session.Debug, "returned_incremental", response)
	session.DefaultBody = response

	return response, nil
}

func StreamSessionInit(streamId int64, chanSize int, isSync bool, role string) (stream *StreamSession) {
	if chanSize <= 0 {
		chanSize = RespChanSize
	}

	stream = &StreamSession{
		StreamId: streamId,
		ChanSize: chanSize,
		ReqDataChan: &streamReader{
			dataChan: make(chan []byte, chanSize),
			closed:   false,
		},
		Role:        role,
		RspDataChan: make(chan *ModerateV2Response, chanSize),
		IsSync:      isSync,
	}

	return
}

// ModerateStream 使用 HTTP POST 建立流式审核连接，并在同步模式下获取结果
func (c *Client) ModerateStream(request *ModerateV2Request, ssn interface{}) (*ModerateV2Response, error) {
	var session *StreamSession

	switch newssn := ssn.(type) {
	case *ModerateV2StreamSession:
		return c.ModerateStreamOld(request, newssn)
	case *StreamSession:
		session = newssn
	default:
		return nil, fmt.Errorf("ssn is error")
	}

	if session == nil {
		return nil, fmt.Errorf("session is error")
	}

	var startErr error
	isFirstCall := false
	session.once.Do(func() {
		isFirstCall = true
		session.Started = true

		if request == nil {
			startErr = fmt.Errorf("ModerateStream request cannot be nil")
			return
		}
		debugLogModerateStreamMessage(session.Debug, "current_increment", request.Message)
		debugLogModerateStreamMessage(session.Debug, "actual_submit", request.Message)

		// 准备初始请求体并塞入通道
		requestBody, err := json.Marshal(request)
		if err != nil {
			startErr = fmt.Errorf("ModerateStream failed to marshal request: %v", err)
			return
		}
		session.ReqDataChan.Send(requestBody)

		// 创建 HTTP 请求，直接使用 ReqDataChan
		targetURL := c.url + "/v2/moderatestream"
		req, err := http.NewRequest("POST", targetURL, session.ReqDataChan)
		if err != nil {
			startErr = fmt.Errorf("ModerateStream failed to create request: %v", err)
			return
		}

		req.Header.Set("X-Scene", request.Scene)
		req.Header.Set("Content-Type", "application/json")

		queries := req.URL.Query()
		queries.Set("Action", "ModerateStream")
		queries.Set("Version", Version)
		queries.Set("X-NotSignBody", "stream")
		queries.Set("isSyncCheck", fmt.Sprintf("%v", session.IsSync))
		queries.Set("X-Role", session.Role)

		// 将修改后的参数重新赋值给URL
		req.URL.RawQuery = queries.Encode()

		// 签名 (流式请求不进行 body 鉴权，传 nil 以触发 UNSIGNED-PAYLOAD)
		if err := c.DoRequestSign(req, nil); err != nil {
			startErr = fmt.Errorf("ModerateStream failed to sign request: %v", err)
			return
		}

		// 将发送请求的操作放在独立协程中，确保不阻塞主流程
		go func() {
			if c.httpClient == nil {
				startErr = fmt.Errorf("ModerateStream httpClient is nil")
				return
			}
			resp, err := c.httpClient.Do(req)
			if err != nil {
				startErr = fmt.Errorf("ModerateStream httpClient.Do: %v\n", err)
				session.RspDataChan <- &ModerateV2Response{
					ResponseMetadata: ResponseMetadata{
						Error: &Error{
							Code:    "SDK_HTTP_ERROR",
							Message: err.Error(),
						},
					},
				}
				close(session.RspDataChan)
				return
			}
			defer resp.Body.Close()
			defer close(session.RspDataChan)

			if resp.StatusCode != http.StatusOK {
				body, _ := io.ReadAll(resp.Body)
				startErr = fmt.Errorf("ModerateStream Server RespCode:%d,error:%v\n", resp.StatusCode, string(body))
				return
			}

			// 解析 chunked JSON 响应
			decoder := json.NewDecoder(resp.Body)
			for {
				response := &ModerateV2Response{}
				if err := decoder.Decode(response); err != nil {
					if err == io.EOF {
						fmt.Printf("ModerateStream response stream parsing finished (EOF)\n")
						break
					}
					fmt.Printf("ModerateStream JSON parsing exception: %v\n", err)
					break
				}

				if response.ResponseMetadata.HTTPCode == 0 {
					response.ResponseMetadata.HTTPCode = resp.StatusCode
				}
				session.RspDataChan <- response
			}
		}()
	})

	if startErr != nil {
		return nil, startErr
	}

	// 2. 如果不是第一次进入此函数的调用，且有新数据，则写入数据通道发送给服务端
	if !isFirstCall && request != nil && request.Message != nil {
		debugLogModerateStreamMessage(session.Debug, "current_increment", request.Message)
		if request.Message.Content != "" || len(request.Message.MultiPart) > 0 {
			debugLogModerateStreamMessage(session.Debug, "actual_submit", request.Message)
			requestBody, err := json.Marshal(request)
			if err == nil {
				session.ReqDataChan.Send(requestBody)
			}
		}
	}

	// 3. 处理流结束标识
	if request != nil && request.UseStream == 2 {
		session.ReqDataChan.Close()
	}

	// 4. 读取当前已有的响应并整合
	var mergedResponse *ModerateV2Response

	mergeFunc := func(base *ModerateV2Response, next *ModerateV2Response) *ModerateV2Response {
		if base == nil {
			return next
		}
		if next == nil {
			return base
		}

		// 整合 Result 中的字段
		// 兼容服务端可能回累计快照，也兼容纯增量片段。
		base.Result.ContentInfo += incrementalStreamString(base.Result.ContentInfo, next.Result.ContentInfo)
		if next.Result.DegradeReason != "" {
			base.Result.DegradeReason = next.Result.DegradeReason
		}

		// 列表 append
		if next.Result.RiskInfo != nil {
			if base.Result.RiskInfo == nil {
				base.Result.RiskInfo = next.Result.RiskInfo
			} else {
				base.Result.RiskInfo.Risks = append(base.Result.RiskInfo.Risks, next.Result.RiskInfo.Risks...)
			}
		}

		if next.Result.PermitInfo != nil {
			if base.Result.PermitInfo == nil {
				base.Result.PermitInfo = next.Result.PermitInfo
			} else {
				base.Result.PermitInfo.Permits = append(base.Result.PermitInfo.Permits, next.Result.PermitInfo.Permits...)
			}
		}

		if next.Result.Decision != nil {
			if base.Result.Decision == nil {
				base.Result.Decision = next.Result.Decision
			} else {
				// 列表 append
				base.Result.Decision.HitStrategyIDs = append(base.Result.Decision.HitStrategyIDs, next.Result.Decision.HitStrategyIDs...)

				// 决策类型以最新的为准
				if next.Result.Decision.DecisionType != 0 {
					base.Result.Decision.DecisionType = next.Result.Decision.DecisionType
				}

				// 整合替换详情
				if next.Result.Decision.Detail != nil && next.Result.Decision.Detail.ReplaceDetail != nil {
					if base.Result.Decision.Detail == nil {
						base.Result.Decision.Detail = next.Result.Decision.Detail
					} else if base.Result.Decision.Detail.ReplaceDetail == nil {
						base.Result.Decision.Detail.ReplaceDetail = next.Result.Decision.Detail.ReplaceDetail
					} else if next.Result.Decision.Detail.ReplaceDetail.Replacement != nil {
						if base.Result.Decision.Detail.ReplaceDetail.Replacement == nil {
							base.Result.Decision.Detail.ReplaceDetail.Replacement = next.Result.Decision.Detail.ReplaceDetail.Replacement
						} else {
							// 兼容服务端可能回累计快照，也兼容纯增量片段。
							base.Result.Decision.Detail.ReplaceDetail.Replacement.Content += incrementalStreamString(
								base.Result.Decision.Detail.ReplaceDetail.Replacement.Content,
								next.Result.Decision.Detail.ReplaceDetail.Replacement.Content,
							)
							// 列表 append
							base.Result.Decision.Detail.ReplaceDetail.Replacement.MultiPart = append(base.Result.Decision.Detail.ReplaceDetail.Replacement.MultiPart, next.Result.Decision.Detail.ReplaceDetail.Replacement.MultiPart...)
						}
					}
				}
			}
		}

		base.Result.Degraded = next.Result.Degraded
		// 元数据以最新的为准
		base.ResponseMetadata = next.ResponseMetadata

		return base
	}

	if request != nil && request.UseStream == 2 {
		// 只有最后一个请求需要一直持续等待（阻塞直到通道关闭）
		for resp := range session.RspDataChan {
			mergedResponse = mergeFunc(mergedResponse, resp)
		}
	} else {
		// 非最后一个请求，尝试非阻塞地读取当前所有可用响应
		for {
			select {
			case resp, ok := <-session.RspDataChan:
				if !ok {
					debugLogModerateStreamResult(session.Debug, "current_response", mergedResponse)
					debugLogModerateStreamResult(session.Debug, "returned_incremental", nil)
					return mergedResponse, nil
				}
				mergedResponse = mergeFunc(mergedResponse, resp)
			default:
				// 无更多可用数据，立即返回
				debugLogModerateStreamResult(session.Debug, "current_response", mergedResponse)
				debugLogModerateStreamResult(session.Debug, "returned_incremental", nil)
				return mergedResponse, nil
			}
		}
	}

	debugLogModerateStreamResult(session.Debug, "current_response", mergedResponse)
	trimmedResponse := trimModerateStreamResponseIncrement(
		mergedResponse,
		&session.LastContentInfo,
		&session.LastReplacementContent,
		&session.PendingContentTail,
		&session.PendingReplacementTail,
		session.CacheWindowBytes,
		request != nil && request.UseStream == 2,
	)
	debugLogModerateStreamResult(session.Debug, "returned_incremental", trimmedResponse)
	return trimmedResponse, nil
}

func confirmModerateStreamReplacement(content string, session *ModerateV2StreamSession, flushTail bool) (string, error) {
	deliveredContent := session.DeliveredReplacementContent
	var confirmedContent string
	if flushTail {
		confirmedContent = content
	} else if session.LastReplacementContent == "" {
		session.LastReplacementContent = content
		return "", nil
	} else {
		confirmedContent = content[:commonPrefixLen(session.LastReplacementContent, content)]
	}
	if !strings.HasPrefix(confirmedContent, deliveredContent) {
		return "", fmt.Errorf("replacement content changed after confirmed prefix")
	}

	incrementalContent := confirmedContent[len(deliveredContent):]
	session.DeliveredReplacementContent = confirmedContent
	session.LastReplacementContent = content
	return incrementalContent, nil
}

func trimModerateStreamReplacement(response *ModerateV2Response, session *ModerateV2StreamSession, flushTail bool) (*ModerateV2Response, error) {
	if response == nil {
		return nil, nil
	}

	trimmed := cloneModerateV2Response(response)
	if trimmed == nil {
		return nil, fmt.Errorf("failed to clone moderate stream response")
	}
	replacement := getModerateReplacementMessage(trimmed)
	fullReplacement := getModerateReplacementMessage(response)
	if replacement != nil && fullReplacement != nil {
		content, err := confirmModerateStreamReplacement(fullReplacement.Content, session, flushTail)
		if err != nil {
			return nil, err
		}
		replacement.Content = content
	}
	return trimmed, nil
}

func trimModerateStreamResponseIncrement(
	response *ModerateV2Response,
	lastContentInfo *string,
	lastReplacementContent *string,
	pendingContentTail *string,
	pendingReplacementTail *string,
	cacheWindowBytes int,
	flushTail bool,
) *ModerateV2Response {
	if response == nil {
		return nil
	}

	trimmed := cloneModerateV2Response(response)
	if trimmed == nil {
		return response
	}

	trimmed.Result.ContentInfo, *pendingContentTail = applyModerateStreamCacheWindow(
		*pendingContentTail,
		incrementalStreamString(*lastContentInfo, response.Result.ContentInfo),
		cacheWindowBytes,
		flushTail,
	)
	*lastContentInfo = response.Result.ContentInfo

	replacement := getModerateReplacementMessage(trimmed)
	fullReplacement := getModerateReplacementMessage(response)
	if replacement != nil && fullReplacement != nil {
		replacement.Content, *pendingReplacementTail = applyModerateStreamCacheWindow(
			*pendingReplacementTail,
			incrementalStreamString(*lastReplacementContent, fullReplacement.Content),
			cacheWindowBytes,
			flushTail,
		)
		*lastReplacementContent = fullReplacement.Content
	}

	return trimmed
}

func getModerateReplacementMessage(response *ModerateV2Response) *MessageV2 {
	if response == nil ||
		response.Result.Decision == nil ||
		response.Result.Decision.Detail == nil ||
		response.Result.Decision.Detail.ReplaceDetail == nil {
		return nil
	}
	return response.Result.Decision.Detail.ReplaceDetail.Replacement
}

func cloneModerateV2Response(response *ModerateV2Response) *ModerateV2Response {
	if response == nil {
		return nil
	}

	raw, err := json.Marshal(response)
	if err != nil {
		return nil
	}

	cloned := &ModerateV2Response{}
	if err := json.Unmarshal(raw, cloned); err != nil {
		return nil
	}

	return cloned
}

func incrementalStreamString(previous string, current string) string {
	if current == "" {
		return ""
	}
	if previous == "" {
		return current
	}

	prefixLen := commonPrefixLen(previous, current)
	if prefixLen >= len(current) {
		return ""
	}

	return current[prefixLen:]
}

func applyModerateStreamCacheWindow(previousTail string, delta string, cacheWindowBytes int, flushTail bool) (string, string) {
	combined := previousTail + delta
	if combined == "" {
		return "", ""
	}
	if flushTail || cacheWindowBytes <= 0 {
		return combined, ""
	}

	stable, tail := splitModerateStreamTail(combined, cacheWindowBytes)
	return stable, tail
}

func splitModerateStreamTail(content string, cacheWindowBytes int) (string, string) {
	if content == "" || cacheWindowBytes <= 0 {
		return content, ""
	}

	idx := len(content)
	heldBytes := 0
	for idx > 0 && heldBytes < cacheWindowBytes {
		_, size := utf8.DecodeLastRuneInString(content[:idx])
		if size <= 0 {
			break
		}
		idx -= size
		heldBytes += size
	}
	if idx < 0 {
		idx = 0
	}

	return content[:idx], content[idx:]
}

func debugLogModerateStreamMessage(enabled bool, stage string, message *MessageV2) {
	if !enabled {
		return
	}
	log.Printf("[llmshield][stream debug] %s content=%s", stage, marshalModerateStreamDebugMessage(message))
}

func debugLogModerateStreamResult(enabled bool, stage string, response *ModerateV2Response) {
	if !enabled {
		return
	}
	if response == nil {
		log.Printf("[llmshield][stream debug] %s content_info=%q replacement=%q", stage, "", "")
		return
	}
	log.Printf(
		"[llmshield][stream debug] %s content_info=%q replacement=%q",
		stage,
		response.Result.ContentInfo,
		getModerateReplacementContent(response),
	)
}

func marshalModerateStreamDebugMessage(message *MessageV2) string {
	if message == nil {
		return "null"
	}

	payload := map[string]interface{}{
		"role":         message.Role,
		"content":      message.Content,
		"content_type": message.ContentType,
	}
	if len(message.MultiPart) > 0 {
		payload["multi_part"] = message.MultiPart
	}

	raw, err := json.Marshal(payload)
	if err != nil {
		return fmt.Sprintf("%q", message.Content)
	}
	return string(raw)
}

func getModerateReplacementContent(response *ModerateV2Response) string {
	if replacement := getModerateReplacementMessage(response); replacement != nil {
		return replacement.Content
	}
	return ""
}

func commonPrefixLen(left string, right string) int {
	leftRest := left
	rightRest := right
	matchedBytes := 0
	for len(leftRest) > 0 && len(rightRest) > 0 {
		leftRune, leftSize := utf8.DecodeRuneInString(leftRest)
		rightRune, rightSize := utf8.DecodeRuneInString(rightRest)
		if leftRune != rightRune || leftSize != rightSize {
			break
		}
		matchedBytes += leftSize
		leftRest = leftRest[leftSize:]
		rightRest = rightRest[rightSize:]
	}

	return matchedBytes
}

func (c *Client) GenerateV2Stream(request *GenerateStreamV2Request) (*GenerateStreamV2Response, error) {
	if request == nil {
		request = &GenerateStreamV2Request{}
	}

	// 将请求结构体序列化为 JSON
	requestBody, err := json.Marshal(request)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request: %w", err)
	}

	// 创建 HTTP 请求
	req, err := http.NewRequest("POST", c.url+"/v2/generate", bytes.NewBuffer(requestBody))

	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	queries := req.URL.Query()
	queries.Set("Action", "Generate")
	queries.Set("Version", Version)
	// 发送 HTTP 请求
	//req.Header.Set("x-api-key", c.api_key)
	req.URL.RawQuery = queries.Encode()
	c.DoRequestSign(req, requestBody)

	// 发送 HTTP 请求
	//req.Header.Set("x-api-key", c.api_key)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to send request: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("bad response code: %d", resp.StatusCode)
	} else {
		return &GenerateStreamV2Response{
			Reader: resp.Body,
		}, nil
	}
}

// Read 实现 io.Reader 接口（核心：每次读取通道中的数据，实现流式发送）
func (sr *streamReader) Read(p []byte) (n int, err error) {
	sr.mu.Lock()
	if len(sr.buffer) > 0 {
		n = copy(p, sr.buffer)
		sr.buffer = sr.buffer[n:]
		sr.mu.Unlock()
		return n, nil
	}

	if sr.closed {
		sr.mu.Unlock()
		return 0, io.EOF
	}
	sr.mu.Unlock()

	for {
		// 从通道中获取数据
		data, ok := <-sr.dataChan
		if !ok {
			sr.mu.Lock()
			sr.closed = true
			sr.mu.Unlock()
			return 0, io.EOF
		}

		// 只有拿到有效数据才返回，否则继续等待
		if len(data) == 0 {
			continue
		}

		sr.mu.Lock()
		n = copy(p, data)
		if n < len(data) {
			sr.buffer = data[n:]
		}
		sr.mu.Unlock()
		return n, nil
	}
}

// Send 向通道中写入数据（供外部调用，发送流式数据）
func (sr *streamReader) Send(data []byte) {
	sr.mu.Lock()
	if sr.closed {
		sr.mu.Unlock()
		return
	}
	ch := sr.dataChan
	sr.mu.Unlock()
	ch <- data
}

// Close 关闭通道（结束流式发送）
func (sr *streamReader) Close() {
	sr.mu.Lock()
	if sr.closed {
		sr.mu.Unlock()
		return
	}
	sr.closed = true
	ch := sr.dataChan
	sr.mu.Unlock()
	close(ch)
}
