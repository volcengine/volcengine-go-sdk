package llmshield

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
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

func TestTrimModerateStreamReplacement(t *testing.T) {
	tests := []struct {
		name     string
		contents []string
		outputs  []string
	}{
		{"adjacent confirmation", []string{"RA", "RAB", "RABC", "RABCD"}, []string{"", "RA", "B", "CD"}},
		{"first EOS", []string{"最终结果"}, []string{"最终结果"}},
		{"Chinese revision", []string{"日", "中国的日", "中国的日本", "中国的日本行"}, []string{"", "", "中国的日", "本行"}},
		{"unconfirmed tail revision", []string{"abcX", "abcY", "abcYZ"}, []string{"", "abc", "YZ"}},
		{"shortened snapshot", []string{"abcX", "abc", "abc", "abcZ"}, []string{"", "abc", "", "Z"}},
		{"Unicode code points", []string{"a😀", "a😁", "a😁b", "a😁bc"}, []string{"", "a", "😁", "bc"}},
		{"empty replacement", []string{"", "a", "ab"}, []string{"", "", "ab"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			session := &ModerateV2StreamSession{}
			joined := ""
			for idx, content := range tt.contents {
				response := buildModerateStreamTestResponse("info-"+content, content)
				trimmed, err := trimModerateStreamReplacement(response, session, idx == len(tt.contents)-1)
				if err != nil {
					t.Fatalf("response[%d]: %v", idx, err)
				}
				assertIncrementContent(t, trimmed, "info-"+content, tt.outputs[idx])
				if getModerateReplacementMessage(response).Content != content {
					t.Fatal("original response was modified")
				}
				joined += getModerateReplacementMessage(trimmed).Content
			}
			if joined != tt.contents[len(tt.contents)-1] {
				t.Fatalf("joined replacement = %q", joined)
			}
		})
	}
}

func TestTrimModerateStreamReplacementRejectsChangedDeliveredPrefix(t *testing.T) {
	for _, flushTail := range []bool{false, true} {
		for _, content := range []string{"ax", ""} {
			session := &ModerateV2StreamSession{}
			for _, initial := range []string{"abc", "abcd"} {
				if _, err := trimModerateStreamReplacement(buildModerateStreamTestResponse("", initial), session, false); err != nil {
					t.Fatal(err)
				}
			}
			response, err := trimModerateStreamReplacement(buildModerateStreamTestResponse("", content), session, flushTail)
			if response != nil || err == nil || err.Error() != "replacement content changed after confirmed prefix" {
				t.Fatalf("flush=%v content=%q: response=%v error=%v", flushTail, content, response, err)
			}
			if session.LastReplacementContent != "abcd" || session.DeliveredReplacementContent != "abc" {
				t.Fatal("conflict advanced confirmation state")
			}
		}
	}
}

func TestTrimModerateStreamReplacementPreservesResponseFields(t *testing.T) {
	session := &ModerateV2StreamSession{}
	response := buildModerateStreamTestResponse("file-info", "RA")
	replacement := getModerateReplacementMessage(response)
	replacement.MultiPart = []*MultiPart{{Content: "完整图片结果", ContentType: ContentTypeV2_TEXT}}
	response.Result.Degraded = true
	response.Result.DegradeReason = "server-reason"
	strategyID := "strategy-id"
	response.Result.Decision.DecisionStrategyID = &strategyID
	response.Result.Decision.HitStrategyIDs = []string{"hit-id"}
	original := cloneModerateV2Response(response)
	trimmed, err := trimModerateStreamReplacement(response, session, false)
	if err != nil {
		t.Fatal(err)
	}
	if trimmed == response || getModerateReplacementMessage(trimmed) == replacement {
		t.Fatal("response was not cloned")
	}
	// Only Replacement.Content may differ from the full server snapshot.
	getModerateReplacementMessage(trimmed).Content = "RA"
	if !reflect.DeepEqual(trimmed, original) || !reflect.DeepEqual(response, original) {
		t.Fatal("response fields changed")
	}
	getModerateReplacementMessage(trimmed).MultiPart[0].Content = "changed"
	if replacement.MultiPart[0].Content != "完整图片结果" {
		t.Fatal("multipart was not deeply cloned")
	}
}

func TestTrimModerateStreamReplacementMissingReplacementPreservesState(t *testing.T) {
	session := &ModerateV2StreamSession{LastReplacementContent: "RA", DeliveredReplacementContent: "R"}
	responses := []*ModerateV2Response{nil, {}, buildModerateStreamTestResponse("file-info", "")}
	responses[2].Result.Decision.Detail.ReplaceDetail.Replacement = nil
	for _, response := range responses {
		trimmed, err := trimModerateStreamReplacement(response, session, true)
		if err != nil || !reflect.DeepEqual(trimmed, response) {
			t.Fatalf("missing replacement changed response: %v", err)
		}
		if session.LastReplacementContent != "RA" || session.DeliveredReplacementContent != "R" {
			t.Fatal("missing replacement advanced confirmation state")
		}
	}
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
	assertIncrementContent(t, res1, "ab", "")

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
	assertIncrementContent(t, res3, "abcde", "ab")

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
	assertIncrementContent(t, res5, "abcdefgh", "cde")

	res6, err := client.ModerateStreamOld(buildModerateStreamTestRequest("i", 2), session)
	if err != nil {
		t.Fatalf("final call failed: %v", err)
	}
	assertIncrementContent(t, res6, "abcdefghi", "fghi")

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
	assertIncrementContent(t, res1, "ab", "")

	res2, err := client.ModerateStreamOld(buildModerateStreamTestRequest("c", 1), session)
	if err != nil {
		t.Fatalf("second call failed: %v", err)
	}
	if res2 != nil {
		t.Fatalf("second call got non-nil response: %+v", res2)
	}
	if session.LastReplacementContent != "ab" || session.DeliveredReplacementContent != "" {
		t.Fatal("unsent request advanced confirmation state")
	}
}

func TestModerateStreamAdvancedReplacementRevisionAndConflict(t *testing.T) {
	for _, flushConflict := range []bool{false, true} {
		t.Run(fmt.Sprintf("flushConflict=%v", flushConflict), func(t *testing.T) {
			snapshots := []string{"日", "中国的日", "中国的日本", "中国的日本行", "ax"}
			responseIndex := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v2/moderate" || r.URL.Query().Get("Action") != "Moderate" {
					t.Error("unexpected streaming endpoint")
				}
				response := buildModerateStreamTestResponse("file-info", snapshots[responseIndex])
				responseIndex++
				response.Result.MsgID = "msg-test"
				if err := json.NewEncoder(w).Encode(response); err != nil {
					t.Error(err)
				}
			}))
			defer server.Close()
			client := New(server.URL, "ak", "sk", "cn-beijing", 0)
			session := &ModerateV2StreamSession{EnableAdvancedMode: true, SendWindowBytes: 1}
			joined := ""
			for idx := 0; idx < 4; idx++ {
				useStream := int64(1)
				if idx == 3 {
					useStream = 2
				}
				response, err := client.ModerateStream(buildModerateStreamTestRequest("a", useStream), session)
				if err != nil {
					t.Fatal(err)
				}
				joined += getModerateReplacementMessage(response).Content
				if response.Result.ContentInfo != "file-info" {
					t.Fatal("ContentInfo was changed")
				}
			}
			if joined != "中国的日本行" {
				t.Fatalf("joined replacement = %q", joined)
			}
			lastResponse := session.DefaultBody
			useStream := int64(1)
			if flushConflict {
				useStream = 2
			}
			response, err := client.ModerateStream(buildModerateStreamTestRequest("b", useStream), session)
			if response != nil || err == nil || err.Error() != "replacement content changed after confirmed prefix" {
				t.Fatalf("conflict response=%v error=%v", response, err)
			}
			if session.DefaultBody != lastResponse || session.DeliveredReplacementContent != joined {
				t.Fatal("conflict changed the last delivered result")
			}
		})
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
