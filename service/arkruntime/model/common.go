package model

import (
	"io"
	"net/http"
	"time"
)

const (
	ClientRequestHeader = "X-Client-Request-Id"
	RetryAfterHeader    = "Retry-After"

	ClientSessionTokenHeader = "X-Session-Token"
	ClientEncryptInfoHeader  = "X-Encrypt-Info"
	ClientIsEncryptedHeader  = "x-is-encrypted"

	DefaultMandatoryRefreshTimeout = 10 * 60 // 10 min
	DefaultAdvisoryRefreshTimeout  = 30 * 60 // 30 min
	DefaultStsTimeout              = 60 * 60 // 1 hour; aligned with GetApiKey default max DurationSeconds

	InitialRetryDelay = 0.5
	MaxRetryDelay     = 8.0

	ErrorRetryBaseDelay = 500 * time.Millisecond
	ErrorRetryMaxDelay  = 8 * time.Second
)

type PromptTokensDetail struct {
	CachedTokens      int  `json:"cached_tokens"`
	ProvisionedTokens *int `json:"provisioned_tokens,omitempty"`
	AudioTokens       *int `json:"audio_tokens,omitempty"`
	AudioCachedTokens *int `json:"audio_cached_tokens,omitempty"`
}

type CompletionTokensDetails struct {
	ReasoningTokens   int  `json:"reasoning_tokens"`
	ProvisionedTokens *int `json:"provisioned_tokens,omitempty"`
	AudioTokens       *int `json:"audio_tokens,omitempty"`
}

type Usage struct {
	PromptTokens            int                     `json:"prompt_tokens"`
	CompletionTokens        int                     `json:"completion_tokens"`
	TotalTokens             int                     `json:"total_tokens"`
	PromptTokensDetails     PromptTokensDetail      `json:"prompt_tokens_details"`
	CompletionTokensDetails CompletionTokensDetails `json:"completion_tokens_details"`
}

type Response interface {
	SetHeader(http.Header)
	GetHeader() http.Header
}

type HttpHeader http.Header

func (h *HttpHeader) SetHeader(header http.Header) {
	*h = HttpHeader(header)
}

func (h *HttpHeader) GetHeader() http.Header {
	return http.Header(*h)
}

func (h *HttpHeader) Header() http.Header {
	return http.Header(*h)
}

type RawResponse struct {
	io.ReadCloser

	HttpHeader
}
