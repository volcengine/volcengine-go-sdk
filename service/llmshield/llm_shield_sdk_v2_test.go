package llmshield

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

func TestTrimModerateStreamResponseIncrementWithCacheWindow(t *testing.T) {
	var (
		lastContentInfo        string
		lastReplacementContent string
		pendingContentTail     string
		pendingReplacementTail string
	)

	resp1 := trimModerateStreamResponseIncrement(
		buildModerateStreamTestResponse("abcdef", "abcdef"),
		&lastContentInfo,
		&lastReplacementContent,
		&pendingContentTail,
		&pendingReplacementTail,
		2,
		false,
	)
	assertIncrementContent(t, resp1, "abcd", "abcd")

	resp2 := trimModerateStreamResponseIncrement(
		buildModerateStreamTestResponse("abcdefghij", "abcdefghij"),
		&lastContentInfo,
		&lastReplacementContent,
		&pendingContentTail,
		&pendingReplacementTail,
		2,
		false,
	)
	assertIncrementContent(t, resp2, "efgh", "efgh")

	resp3 := trimModerateStreamResponseIncrement(
		buildModerateStreamTestResponse("abcdefghijkl", "abcdefghijkl"),
		&lastContentInfo,
		&lastReplacementContent,
		&pendingContentTail,
		&pendingReplacementTail,
		2,
		true,
	)
	assertIncrementContent(t, resp3, "ijkl", "ijkl")
}

func TestModerateStreamOldDefaultsToOriginalBehavior(t *testing.T) {
	var (
		mu       sync.Mutex
		contents []string
	)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("read body: %v", err)
		}

		var payload map[string]json.RawMessage
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Fatalf("unmarshal request body: %v", err)
		}

		rawMessage, ok := payload["Message"]
		if !ok {
			t.Fatalf("request body missing Message field: %s", string(body))
		}

		var message map[string]interface{}
		if err := json.Unmarshal(rawMessage, &message); err != nil {
			t.Fatalf("unmarshal message: %v", err)
		}

		content, _ := message["Content"].(string)
		mu.Lock()
		contents = append(contents, content)
		mu.Unlock()

		response := buildModerateStreamTestResponse(content, content)
		response.Result.MsgID = "msg-test"
		raw, err := json.Marshal(response)
		if err != nil {
			t.Fatalf("marshal response: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(raw)
	}))
	defer server.Close()

	client := &Client{
		url:        server.URL,
		httpClient: server.Client(),
		ak:         "ak",
		sk:         "sk",
		region:     "cn-beijing",
	}

	session := &ModerateV2StreamSession{}

	res1, err := client.ModerateStreamOld(buildModerateStreamTestRequest("ab", 1), session)
	if err != nil {
		t.Fatalf("first call failed: %v", err)
	}
	assertIncrementContent(t, res1, "ab", "ab")

	res2, err := client.ModerateStreamOld(buildModerateStreamTestRequest("c", 1), session)
	if err != nil {
		t.Fatalf("second call failed: %v", err)
	}
	if res2 == nil {
		t.Fatalf("second call returned nil response")
	}
	assertIncrementContent(t, res2, "ab", "ab")

	res3, err := client.ModerateStreamOld(buildModerateStreamTestRequest("de", 1), session)
	if err != nil {
		t.Fatalf("third call failed: %v", err)
	}
	assertIncrementContent(t, res3, "ab", "ab")

	res4, err := client.ModerateStreamOld(buildModerateStreamTestRequest("f", 1), session)
	if err != nil {
		t.Fatalf("fourth call failed: %v", err)
	}
	if res4 == nil {
		t.Fatalf("fourth call returned nil response")
	}
	assertIncrementContent(t, res4, "ab", "ab")

	res5, err := client.ModerateStreamOld(buildModerateStreamTestRequest("gh", 2), session)
	if err != nil {
		t.Fatalf("final call failed: %v", err)
	}
	assertIncrementContent(t, res5, "abcdefgh", "abcdefgh")

	mu.Lock()
	defer mu.Unlock()
	expectedContents := []string{"ab", "abcdefgh"}
	if len(contents) != len(expectedContents) {
		t.Fatalf("request count mismatch, got %d want %d, contents=%v", len(contents), len(expectedContents), contents)
	}
	for idx, expected := range expectedContents {
		if contents[idx] != expected {
			t.Fatalf("request content[%d]=%q want %q", idx, contents[idx], expected)
		}
	}
}

func TestModerateStreamOldAdvancedModeUsesFixedWindowAndIncrementalReturn(t *testing.T) {
	var (
		mu       sync.Mutex
		contents []string
	)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("read body: %v", err)
		}

		var payload map[string]json.RawMessage
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Fatalf("unmarshal request body: %v", err)
		}

		rawMessage, ok := payload["Message"]
		if !ok {
			t.Fatalf("request body missing Message field: %s", string(body))
		}

		var message map[string]interface{}
		if err := json.Unmarshal(rawMessage, &message); err != nil {
			t.Fatalf("unmarshal message: %v", err)
		}

		content, _ := message["Content"].(string)
		mu.Lock()
		contents = append(contents, content)
		mu.Unlock()

		response := buildModerateStreamTestResponse(content, content)
		response.Result.MsgID = "msg-test"
		raw, err := json.Marshal(response)
		if err != nil {
			t.Fatalf("marshal response: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(raw)
	}))
	defer server.Close()

	client := &Client{
		url:        server.URL,
		httpClient: server.Client(),
		ak:         "ak",
		sk:         "sk",
		region:     "cn-beijing",
	}

	session := &ModerateV2StreamSession{
		EnableAdvancedMode: true,
		SendWindowBytes:    3,
	}

	res1, err := client.ModerateStreamOld(buildModerateStreamTestRequest("ab", 1), session)
	if err != nil {
		t.Fatalf("first call failed: %v", err)
	}
	assertIncrementContent(t, res1, "ab", "ab")

	res2, err := client.ModerateStreamOld(buildModerateStreamTestRequest("c", 1), session)
	if err != nil {
		t.Fatalf("second call failed: %v", err)
	}
	if res2 != nil {
		t.Fatalf("second call got non-nil response: %+v", res2)
	}

	res3, err := client.ModerateStreamOld(buildModerateStreamTestRequest("de", 1), session)
	if err != nil {
		t.Fatalf("third call failed: %v", err)
	}
	assertIncrementContent(t, res3, "cde", "cde")

	res4, err := client.ModerateStreamOld(buildModerateStreamTestRequest("f", 1), session)
	if err != nil {
		t.Fatalf("fourth call failed: %v", err)
	}
	if res4 != nil {
		t.Fatalf("fourth call got non-nil response: %+v", res4)
	}

	res5, err := client.ModerateStreamOld(buildModerateStreamTestRequest("gh", 1), session)
	if err != nil {
		t.Fatalf("fifth call failed: %v", err)
	}
	assertIncrementContent(t, res5, "fgh", "fgh")

	res6, err := client.ModerateStreamOld(buildModerateStreamTestRequest("i", 2), session)
	if err != nil {
		t.Fatalf("final call failed: %v", err)
	}
	assertIncrementContent(t, res6, "i", "i")

	mu.Lock()
	defer mu.Unlock()
	expectedContents := []string{"ab", "abcde", "abcdefgh", "abcdefghi"}
	if len(contents) != len(expectedContents) {
		t.Fatalf("request count mismatch, got %d want %d, contents=%v", len(contents), len(expectedContents), contents)
	}
	for idx, expected := range expectedContents {
		if contents[idx] != expected {
			t.Fatalf("request content[%d]=%q want %q", idx, contents[idx], expected)
		}
	}
}

func TestModerateStreamOldReturnsNilWhenOptedIn(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("read body: %v", err)
		}

		var payload map[string]json.RawMessage
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Fatalf("unmarshal request body: %v", err)
		}

		rawMessage := payload["Message"]
		var message map[string]interface{}
		if err := json.Unmarshal(rawMessage, &message); err != nil {
			t.Fatalf("unmarshal message: %v", err)
		}

		content, _ := message["Content"].(string)
		response := buildModerateStreamTestResponse(content, content)
		response.Result.MsgID = "msg-test"
		raw, err := json.Marshal(response)
		if err != nil {
			t.Fatalf("marshal response: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(raw)
	}))
	defer server.Close()

	client := &Client{
		url:        server.URL,
		httpClient: server.Client(),
		ak:         "ak",
		sk:         "sk",
		region:     "cn-beijing",
	}

	session := &ModerateV2StreamSession{
		EnableAdvancedMode: true,
		SendWindowBytes:    4,
	}

	res1, err := client.ModerateStreamOld(buildModerateStreamTestRequest("ab", 1), session)
	if err != nil {
		t.Fatalf("first call failed: %v", err)
	}
	assertIncrementContent(t, res1, "ab", "ab")

	res2, err := client.ModerateStreamOld(buildModerateStreamTestRequest("c", 1), session)
	if err != nil {
		t.Fatalf("second call failed: %v", err)
	}
	if res2 != nil {
		t.Fatalf("second call got non-nil response: %+v", res2)
	}
}

func buildModerateStreamTestRequest(content string, useStream int64) *ModerateV2Request {
	return &ModerateV2Request{
		Message: &MessageV2{
			Role:        "assistant",
			Content:     content,
			ContentType: ContentTypeV2_TEXT,
		},
		Scene:     "test-scene",
		UseStream: useStream,
	}
}

func buildModerateStreamTestResponse(contentInfo string, replacement string) *ModerateV2Response {
	return &ModerateV2Response{
		ResponseMetadata: ResponseMetadata{
			RequestId: "req-test",
			HTTPCode:  http.StatusOK,
		},
		Result: ModerateV2Result{
			ContentInfo: contentInfo,
			Decision: &DecisionV2{
				Detail: &DecisionDetailV2{
					ReplaceDetail: &ReplaceDetailV2{
						Replacement: &MessageV2{
							Role:        "assistant",
							Content:     replacement,
							ContentType: ContentTypeV2_TEXT,
						},
					},
				},
			},
		},
	}
}

func assertIncrementContent(t *testing.T, response *ModerateV2Response, wantContent string, wantReplacement string) {
	t.Helper()
	if response == nil {
		t.Fatalf("response is nil")
	}
	if response.Result.ContentInfo != wantContent {
		t.Fatalf("content info = %q want %q", response.Result.ContentInfo, wantContent)
	}

	gotReplacement := ""
	if replacement := getModerateReplacementMessage(response); replacement != nil {
		gotReplacement = replacement.Content
	}
	if gotReplacement != wantReplacement {
		t.Fatalf("replacement = %q want %q", gotReplacement, wantReplacement)
	}
}
