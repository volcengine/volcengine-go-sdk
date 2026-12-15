package agentkit

import (
	"encoding/json"
	"reflect"
	"strings"

	"github.com/volcengine/volcengine-go-sdk/volcengine/request"
	"github.com/volcengine/volcengine-go-sdk/volcengine/volcengineerr"
	"github.com/volcengine/volcengine-go-sdk/volcengine/volcenginequery"
)

// The shared body builder discards Marshal errors. Detect invalid dynamic
// values here, so an invalid request cannot be sent as an empty body.
func buildJSONModels(r *request.Request) {
	if r.HTTPRequest.Method != "GET" && strings.Contains(strings.ToLower(r.HTTPRequest.Header.Get("Content-Type")), "application/json") {
		if _, err := json.Marshal(r.Params); err != nil {
			r.Error = volcengineerr.New("SerializationError", "failed encoding AgentKit JSON request", err)
			return
		}
	}
	volcenginequery.Build(r)
}

// Omit unset configuration arrays while preserving explicit empty arrays.
// Unlike omitempty, this keeps [] available to clear an existing configuration.
// RawMessage prevents an intermediate conversion from rounding JSON numbers.
func marshalInputLists(input interface{}) ([]byte, error) {
	data, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, err
	}
	value := reflect.ValueOf(input)
	for i := 0; i < value.NumField(); i++ {
		field := value.Type().Field(i)
		if field.PkgPath != "" || field.Tag.Get("required") == "true" || strings.Contains(field.Tag.Get("json"), ",omitempty") || value.Field(i).Kind() != reflect.Slice || !value.Field(i).IsNil() {
			continue
		}
		name := strings.Split(field.Tag.Get("json"), ",")[0]
		if name == "" {
			name = field.Name
		}
		delete(fields, name)
	}
	return json.Marshal(fields)
}
