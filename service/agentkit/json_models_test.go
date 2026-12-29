package agentkit

import (
	"bytes"
	"encoding/json"
	"io/ioutil"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/volcengine/volcengine-go-sdk/volcengine"
	"github.com/volcengine/volcengine-go-sdk/volcengine/credentials"
	"github.com/volcengine/volcengine-go-sdk/volcengine/request"
	"github.com/volcengine/volcengine-go-sdk/volcengine/response"
	"github.com/volcengine/volcengine-go-sdk/volcengine/session"
	"github.com/volcengine/volcengine-go-sdk/volcengine/volcengineerr"
)

var modelInterface = reflect.TypeOf((*jsonModel)(nil)).Elem()
var dynamicFixture = json.RawMessage(`{"mixed":[false,null,{"Id":"model","large":9007199254740993}],"empty":{},"zero":0,"text":"中文&=+"}`)
var metadataFixture = json.RawMessage(`{"owner":"fixture","nested":{"enabled":true},"items":["x",null]}`)

func collectModels(typ reflect.Type, models map[reflect.Type]bool) bool {
	if typ.Kind() == reflect.Ptr || typ.Kind() == reflect.Slice {
		return collectModels(typ.Elem(), models)
	}
	if typ.Implements(modelInterface) {
		models[typ] = true
		return true
	}
	found := false
	if typ.Kind() == reflect.Struct {
		for i := 0; i < typ.NumField(); i++ {
			field := typ.Field(i)
			if field.PkgPath == "" {
				found = collectModels(field.Type, models) || found
			}
		}
	}
	return found
}

// Discover models through every public typed Request method, so the test
// cannot accidentally limit coverage to Metadata or a hand-picked API list.
func modelRequests() ([]reflect.Method, map[reflect.Type]bool) {
	clientType := reflect.TypeOf((*AGENTKIT)(nil))
	models := map[reflect.Type]bool{}
	methods := []reflect.Method{}
	for i := 0; i < clientType.NumMethod(); i++ {
		method := clientType.Method(i)
		if !strings.HasSuffix(method.Name, "Request") || strings.HasSuffix(method.Name, "CommonRequest") ||
			method.Type.NumIn() != 2 || method.Type.NumOut() != 2 ||
			method.Type.In(1).Kind() != reflect.Ptr || method.Type.In(1).Elem().Kind() != reflect.Struct {
			continue
		}
		input := collectModels(method.Type.In(1), models)
		output := collectModels(method.Type.Out(1), models)
		if input || output {
			methods = append(methods, method)
		}
	}
	return methods, models
}

func canonical(t *testing.T, data []byte) []byte {
	t.Helper()
	var value interface{}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		t.Fatal(err)
	}
	result, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestAllOpaqueModelsRoundTrip(t *testing.T) {
	methods, models := modelRequests()
	if len(models) != 211 || len(methods) != 50 {
		t.Fatalf("coverage changed: %d models, %d APIs; expected 211/50", len(models), len(methods))
	}
	names := make([]reflect.Type, 0, len(models))
	for typ := range models {
		names = append(names, typ)
	}
	sort.Slice(names, func(i, j int) bool { return names[i].Name() < names[j].Name() })
	fixtures := []string{string(dynamicFixture), `{}`, `[]`, `["x",false,null,9007199254740993]`, `"model-id"`, `true`, `0`, `9007199254740993`, `null`}
	for _, typ := range names {
		t.Run(typ.Name(), func(t *testing.T) {
			for _, fixture := range fixtures {
				target := reflect.New(typ).Interface()
				if err := json.Unmarshal([]byte(fixture), target); err != nil {
					t.Fatal(err)
				}
				actual, err := json.Marshal(target)
				if err != nil || !bytes.Equal(canonical(t, actual), canonical(t, []byte(fixture))) {
					t.Fatalf("lost JSON value %s: %s, error %v", fixture, actual, err)
				}
			}
			zero, err := json.Marshal(reflect.New(typ).Interface())
			if err != nil || string(zero) != "{}" {
				t.Fatalf("empty model compatibility: %s, %v", zero, err)
			}
		})
	}
	t.Logf("Covered all %d opaque models in %d APIs", len(models), len(methods))
}

func fixtureFor(typ reflect.Type) interface{} {
	switch typ.Kind() {
	case reflect.Ptr:
		return fixtureFor(typ.Elem())
	case reflect.Struct:
		if typ.Implements(modelInterface) {
			return dynamicFixture
		}
		value := map[string]interface{}{}
		for i := 0; i < typ.NumField(); i++ {
			field := typ.Field(i)
			if field.PkgPath != "" || field.Name == "Metadata" && strings.Contains(field.Type.String(), "response.ResponseMetadata") {
				continue
			}
			name := strings.Split(field.Tag.Get("json"), ",")[0]
			if name == "-" {
				continue
			}
			if name == "" {
				name = field.Name
			}
			value[name] = fixtureFor(field.Type)
		}
		return value
	case reflect.Slice:
		if typ.Elem().Kind() == reflect.Uint8 {
			return []byte("fixture")
		}
		return []interface{}{fixtureFor(typ.Elem())}
	case reflect.Map:
		return metadataFixture
	case reflect.String:
		return "fixture"
	case reflect.Bool:
		return true
	case reflect.Int, reflect.Int32, reflect.Int64, reflect.Float32, reflect.Float64:
		return 1
	}
	return nil
}

func verifyModels(t *testing.T, value reflect.Value) {
	t.Helper()
	if value.Kind() == reflect.Ptr {
		if value.IsNil() {
			t.Fatal("missing populated model")
		}
		verifyModels(t, value.Elem())
		return
	}
	if value.Type().Implements(modelInterface) {
		data, err := json.Marshal(value.Interface())
		if err != nil || !bytes.Equal(canonical(t, data), canonical(t, dynamicFixture)) {
			t.Fatalf("lost %s in response: %s (%v)", value.Type(), data, err)
		}
		return
	}
	if value.Kind() == reflect.Struct {
		for i := 0; i < value.NumField(); i++ {
			field := value.Type().Field(i)
			if field.PkgPath == "" && collectModels(field.Type, map[reflect.Type]bool{}) {
				verifyModels(t, value.Field(i))
			}
		}
	} else if value.Kind() == reflect.Slice {
		for i := 0; i < value.Len(); i++ {
			verifyModels(t, value.Index(i))
		}
	}
}

func testClient(endpoint string) *AGENTKIT {
	config := volcengine.NewConfig().WithRegion("cn-beijing").WithMaxRetries(0).
		WithCredentials(credentials.NewStaticCredentials("fixture-ak", "fixture-sk", ""))
	if endpoint != "" {
		config.WithEndpoint(endpoint).WithDisableSSL(true)
	}
	return New(session.Must(session.NewSession(config)))
}

func TestAllAffectedTypedRequestsAndResponses(t *testing.T) {
	methods, _ := modelRequests()
	for _, method := range methods {
		t.Run(strings.TrimSuffix(method.Name, "Request"), func(t *testing.T) {
			input := reflect.New(method.Type.In(1).Elem())
			data, err := json.Marshal(fixtureFor(input.Type()))
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(data, input.Interface()); err != nil {
				t.Fatal(err)
			}
			reply, err := json.Marshal(map[string]interface{}{
				"ResponseMetadata": map[string]interface{}{"RequestId": "fixture-request", "Action": strings.TrimSuffix(method.Name, "Request")},
				"Result":           fixtureFor(method.Type.Out(1)),
			})
			if err != nil {
				t.Fatal(err)
			}
			sent := make(chan []byte, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := ioutil.ReadAll(r.Body)
				sent <- body
				w.Header().Set("Content-Type", "application/json")
				w.Write(reply)
			}))
			defer server.Close()
			client := testClient(server.URL)
			called := method.Func.Call([]reflect.Value{reflect.ValueOf(client), input})
			req := called[0].Interface().(*request.Request)
			if err := req.Build(); err != nil {
				t.Fatal(err)
			}
			if req.HTTPRequest.Method == "POST" {
				body, _ := ioutil.ReadAll(req.HTTPRequest.Body)
				want, _ := json.Marshal(input.Interface())
				if !bytes.Equal(canonical(t, body), canonical(t, want)) {
					t.Fatalf("typed body lost fields: %s", body)
				}
				req.SetBufferBody(body)
			} else {
				values := req.HTTPRequest.URL.Query()
				// These GET schemas have opaque values at the top level.
				for i := 0; i < input.Elem().NumField(); i++ {
					field := input.Elem().Type().Field(i)
					if field.PkgPath == "" && field.Type.Implements(modelInterface) {
						actual := values.Get(field.Name)
						if !bytes.Equal(canonical(t, []byte(actual)), canonical(t, dynamicFixture)) {
							t.Fatalf("lost GET %s: %s", field.Name, actual)
						}
					}
				}
			}
			if err := req.Send(); err != nil {
				t.Fatal(err)
			}
			if req.HTTPRequest.Method == "POST" {
				want, _ := json.Marshal(input.Interface())
				actual := <-sent
				if !bytes.Equal(canonical(t, actual), canonical(t, want)) {
					t.Fatalf("sent body lost fields: %s", actual)
				}
				logJSONEvidence(t, req, actual, reply, called[1].Interface())
			} else {
				logJSONEvidence(t, req, nil, reply, called[1].Interface())
			}
			verifyModels(t, called[1])
			metadata := called[1].Elem().FieldByName("Metadata")
			if !metadata.IsValid() || metadata.IsNil() || req.Metadata.RequestId != "fixture-request" {
				t.Fatalf("platform metadata lost: %+v", req.Metadata)
			}
		})
	}
}

func TestJSONValueNullAndInvalidInput(t *testing.T) {
	var input CreateAgentInput
	if err := json.Unmarshal([]byte(`{"Name":"fixture","Payload":null}`), &input); err != nil || input.Payload != nil {
		t.Fatalf("null pointer: %+v, %v", input, err)
	}
	input.SetPayload(&PayloadForCreateAgentInput{})
	input.Payload.SetValue(nil)
	data, _ := json.Marshal(input)
	if !bytes.Contains(data, []byte(`"Payload":null`)) {
		t.Fatal(string(data))
	}
	input.Payload.SetValue(make(chan int))
	req, _ := testClient("").CreateAgentRequest(&input)
	if err := req.Build(); err == nil || !strings.Contains(err.Error(), "SerializationError") {
		t.Fatalf("invalid JSON accepted: %v", err)
	}
}

func TestJSONBodyPreservesInputAndDefaults(t *testing.T) {
	input := (&CreateRuntimeTemplateInput{}).SetName("fixture").SetRoleName("fixture").SetClientToken("fixture").
		SetEnvs(&EnvsForCreateRuntimeTemplateInput{JSONValue: JSONValue{Value: map[string]interface{}{"LOG_LEVEL": "info&=+"}}})
	before, _ := json.Marshal(input)
	req, _ := testClient("").CreateRuntimeTemplateRequest(input)
	if err := req.Build(); err != nil {
		t.Fatal(err)
	}
	after, _ := json.Marshal(input)
	body, _ := ioutil.ReadAll(req.HTTPRequest.Body)
	if !bytes.Equal(before, after) || !bytes.Equal(canonical(t, body), canonical(t, before)) {
		t.Fatalf("input or body changed: %s / %s", after, body)
	}
	if req.HTTPRequest.URL.Query().Get("Action") != "CreateRuntimeTemplate" {
		t.Fatal(req.HTTPRequest.URL.RawQuery)
	}
}

func TestOptionalListFiltersAreOmitted(t *testing.T) {
	for _, input := range []interface{}{&ListAgentsInput{}, &ListHarnessesInput{}, &ListEnvironmentsInput{}} {
		data, err := json.Marshal(input)
		if err != nil || bytes.Contains(data, []byte(`"Filters":`)) || bytes.Contains(data, []byte(`"Type":`)) {
			t.Fatalf("unset optional filters must be omitted: %s, %v", data, err)
		}
	}
	input := (&ListEnvironmentsInput{}).SetType([]*string{volcengine.String("SelfHosted")}).
		SetFilters([]*FilterForListEnvironmentsInput{(&FilterForListEnvironmentsInput{}).SetName("name")})
	data, err := json.Marshal(input)
	if err != nil || !bytes.Contains(data, []byte(`"Type":["SelfHosted"]`)) || !bytes.Contains(data, []byte(`"Filters":[`)) {
		t.Fatalf("populated filters lost: %s, %v", data, err)
	}
}

func TestUnsetAndEmptyConfigurationArrays(t *testing.T) {
	cases := []struct {
		input  interface{}
		fields []string
	}{
		{&CreateAgentInput{}, []string{"Tools", "Skills", "McpServers", "KnowledgeContexts"}},
		{&UpdateAgentInput{}, []string{"Tools", "Skills", "McpServers", "KnowledgeContexts"}},
		{&CreateHarnessInput{}, []string{"Tools", "Skills", "McpServers", "KnowledgeContexts"}},
		{&UpdateHarnessInput{}, []string{"Tools", "Skills", "McpServers", "KnowledgeContexts"}},
		{&CheckAuthzAccessInput{}, []string{"Checks", "References"}},
		{&ReferenceForCheckAuthzAccessInput{}, []string{"Parents"}},
		{&ApigConfigForCreateOrgServiceInput{}, []string{"SubnetIds", "ZoneIds"}},
		{&GrantAuthzPermissionInput{}, []string{"Groups"}},
		{&GroupForGrantAuthzPermissionInput{}, []string{"ActionKeys", "Principals", "Resources"}},
		{&UpdateAuthzPermissionInput{}, []string{"Changes"}},
		{&ChangeForUpdateAuthzPermissionInput{}, []string{"Add", "Remove"}},
		{&AddForUpdateAuthzPermissionInput{}, []string{"ActionKeys", "Principals", "Resources"}},
		{&RemoveForUpdateAuthzPermissionInput{}, []string{"ActionKeys", "Principals", "Resources"}},
	}
	for _, test := range cases {
		t.Run(reflect.TypeOf(test.input).Elem().Name(), func(t *testing.T) {
			value := reflect.ValueOf(test.input).Elem()
			data, err := json.Marshal(test.input)
			if err != nil {
				t.Fatal(err)
			}
			for _, name := range test.fields {
				if bytes.Contains(data, []byte(`"`+name+`":`)) {
					t.Fatalf("unset %s must be omitted: %s", name, data)
				}
				field := value.FieldByName(name)
				field.Set(reflect.MakeSlice(field.Type(), 0, 0))
			}
			data, err = json.Marshal(test.input)
			for _, name := range test.fields {
				if err != nil || !bytes.Contains(data, []byte(`"`+name+`":[]`)) {
					t.Fatalf("explicit empty %s must be preserved: %s, %v", name, data, err)
				}
			}
		})
	}
}

func collectBusinessMetadata(typ reflect.Type, maps map[reflect.Type]bool) bool {
	if typ.Kind() == reflect.Ptr || typ.Kind() == reflect.Slice {
		return collectBusinessMetadata(typ.Elem(), maps)
	}
	if typ.Kind() == reflect.Map && strings.HasPrefix(typ.Name(), "MetadataFor") {
		maps[typ] = true
		return true
	}
	found := false
	if typ.Kind() == reflect.Struct {
		for i := 0; i < typ.NumField(); i++ {
			field := typ.Field(i)
			if field.PkgPath == "" {
				found = collectBusinessMetadata(field.Type, maps) || found || field.Name == "ServiceMetadata"
			}
		}
	}
	return found
}

func verifyBusinessMetadata(t *testing.T, value reflect.Value) {
	t.Helper()
	if value.Kind() == reflect.Ptr {
		if value.IsNil() {
			t.Fatalf("missing %s", value.Type())
		}
		verifyBusinessMetadata(t, value.Elem())
		return
	}
	if value.Kind() == reflect.Map && strings.HasPrefix(value.Type().Name(), "MetadataFor") {
		data, err := json.Marshal(value.Interface())
		if err != nil || !bytes.Equal(canonical(t, data), canonical(t, metadataFixture)) {
			t.Fatalf("business metadata lost: %s, %v", data, err)
		}
		return
	}
	if value.Kind() == reflect.Struct {
		for i := 0; i < value.NumField(); i++ {
			field := value.Type().Field(i)
			if field.Name == "ServiceMetadata" {
				data, err := json.Marshal(value.Field(i).Interface())
				want, _ := json.Marshal(fixtureFor(field.Type))
				if err != nil || !bytes.Equal(canonical(t, data), canonical(t, want)) {
					t.Fatalf("business metadata lost: %s, want %s, %v", data, want, err)
				}
			} else if field.PkgPath == "" && collectBusinessMetadata(field.Type, map[reflect.Type]bool{}) {
				verifyBusinessMetadata(t, value.Field(i))
			}
		}
	} else if value.Kind() == reflect.Slice {
		if value.Len() != 1 {
			t.Fatalf("response list lost: %s", value.Type())
		}
		verifyBusinessMetadata(t, value.Index(0))
	}
}

func TestAllBusinessAndPlatformMetadata(t *testing.T) {
	clientType := reflect.TypeOf((*AGENTKIT)(nil))
	maps := map[reflect.Type]bool{}
	apis, conflicts := 0, 0
	for i := 0; i < clientType.NumMethod(); i++ {
		method := clientType.Method(i)
		if !strings.HasSuffix(method.Name, "Request") || strings.HasSuffix(method.Name, "CommonRequest") ||
			method.Type.NumIn() != 2 || method.Type.NumOut() != 2 ||
			method.Type.In(1).Kind() != reflect.Ptr || method.Type.In(1).Elem().Kind() != reflect.Struct ||
			!collectBusinessMetadata(method.Type.Out(1), maps) {
			continue
		}
		apis++
		t.Run(strings.TrimSuffix(method.Name, "Request"), func(t *testing.T) {
			input := reflect.New(method.Type.In(1).Elem())
			data, _ := json.Marshal(fixtureFor(input.Type()))
			if err := json.Unmarshal(data, input.Interface()); err != nil {
				t.Fatal(err)
			}
			reply, err := json.Marshal(map[string]interface{}{
				"ResponseMetadata": map[string]interface{}{"RequestId": "metadata-request", "Action": strings.TrimSuffix(method.Name, "Request")},
				"Result":           fixtureFor(method.Type.Out(1)),
			})
			if err != nil {
				t.Fatal(err)
			}
			sent := make(chan []byte, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := ioutil.ReadAll(r.Body)
				sent <- body
				w.Header().Set("Content-Type", "application/json")
				w.Write(reply)
			}))
			defer server.Close()
			called := method.Func.Call([]reflect.Value{reflect.ValueOf(testClient(server.URL)), input})
			req := called[0].Interface().(*request.Request)
			if err := req.Send(); err != nil {
				t.Fatal(err)
			}
			body := <-sent
			wantBody, _ := json.Marshal(input.Interface())
			if !bytes.Equal(canonical(t, body), canonical(t, wantBody)) {
				t.Fatalf("metadata API request body changed: %s", body)
			}
			logJSONEvidence(t, req, body, reply, called[1].Interface())
			verifyBusinessMetadata(t, called[1])
			output := called[1].Elem()
			platform := output.FieldByName("Metadata").Interface().(*response.ResponseMetadata)
			if platform == nil || platform.RequestId != "metadata-request" || req.Metadata.RequestId != platform.RequestId {
				t.Fatalf("platform metadata lost: %+v", platform)
			}
			business := output.FieldByName("ServiceMetadata")
			if business.IsValid() {
				conflicts++
				called[1].MethodByName("SetMetadata").Call([]reflect.Value{business})
				if output.FieldByName("Metadata").Interface() != platform {
					t.Fatal("SetMetadata overwrote platform metadata")
				}
				encoded, err := json.Marshal(called[1].Interface())
				var fields map[string]json.RawMessage
				if err != nil {
					t.Fatal(err)
				}
				if err := json.Unmarshal(encoded, &fields); err != nil {
					t.Fatal(err)
				}
				if _, ok := fields["ResponseMetadata"]; !ok {
					t.Fatal("missing ResponseMetadata JSON field")
				}
				want, _ := json.Marshal(business.Interface())
				if !bytes.Equal(canonical(t, fields["Metadata"]), canonical(t, want)) {
					t.Fatalf("business JSON field changed: %s", encoded)
				}
				if method.Name == "GetSessionRequest" {
					for _, name := range []string{"EfsMountConfigs", "TosMountPoints"} {
						want, _ := json.Marshal(output.FieldByName(name).Interface())
						if !bytes.Equal(canonical(t, fields[name]), canonical(t, want)) {
							t.Fatalf("GetSession lost %s: %s", name, encoded)
						}
					}
				}
			}
		})
	}
	if apis != 29 || len(maps) != 28 || conflicts != 22 {
		t.Fatalf("metadata coverage changed: %d APIs, %d maps, %d conflicts; expected 29/28/22", apis, len(maps), conflicts)
	}
}

func TestNewAPIOptionalArraysInTypedBodies(t *testing.T) {
	cases := []struct {
		method string
		input  string
		want   string
	}{
		{"CheckAuthzAccessRequest", `{"IdentityToken":"fixture","Checks":[{}],"References":[{}]}`,
			`{"IdentityToken":"fixture","Checks":[{}],"References":[{}]}`},
		{"CheckAuthzAccessRequest", `{"IdentityToken":"fixture","Checks":[],"References":[{"Parents":[]}]}`,
			`{"IdentityToken":"fixture","Checks":[],"References":[{"Parents":[]}]}`},
		{"CreateOrgServiceRequest", `{"OrgId":"fixture","ServiceType":"fixture","ApigConfig":{}}`,
			`{"OrgId":"fixture","ServiceType":"fixture","ApigConfig":{}}`},
		{"CreateOrgServiceRequest", `{"OrgId":"fixture","ServiceType":"fixture","ApigConfig":{"SubnetIds":[],"ZoneIds":[]}}`,
			`{"OrgId":"fixture","ServiceType":"fixture","ApigConfig":{"SubnetIds":[],"ZoneIds":[]}}`},
		{"GrantAuthzPermissionRequest", `{"EntityKind":"fixture","Type":"fixture","Groups":[{}]}`,
			`{"EntityKind":"fixture","Type":"fixture","Groups":[{}]}`},
		{"GrantAuthzPermissionRequest", `{"EntityKind":"fixture","Type":"fixture","Groups":[{"ActionKeys":[],"Principals":[],"Resources":[]}]}`,
			`{"EntityKind":"fixture","Type":"fixture","Groups":[{"ActionKeys":[],"Principals":[],"Resources":[]}]}`},
		{"UpdateAuthzPermissionRequest", `{"Changes":[{"Add":[{}],"Remove":[{}]}]}`,
			`{"Changes":[{"Add":[{}],"Remove":[{}]}]}`},
		{"UpdateAuthzPermissionRequest", `{"Changes":[{"Add":[{"ActionKeys":[],"Principals":[],"Resources":[]}],"Remove":[]}]}`,
			`{"Changes":[{"Add":[{"ActionKeys":[],"Principals":[],"Resources":[]}],"Remove":[]}]}`},
	}
	client := testClient("")
	for _, test := range cases {
		t.Run(test.method+"/"+test.input, func(t *testing.T) {
			method := reflect.ValueOf(client).MethodByName(test.method)
			input := reflect.New(method.Type().In(0).Elem())
			if err := json.Unmarshal([]byte(test.input), input.Interface()); err != nil {
				t.Fatal(err)
			}
			req := method.Call([]reflect.Value{input})[0].Interface().(*request.Request)
			if err := req.Build(); err != nil {
				t.Fatal(err)
			}
			body, err := ioutil.ReadAll(req.HTTPRequest.Body)
			if err != nil || !bytes.Equal(canonical(t, body), canonical(t, []byte(test.want))) {
				t.Fatalf("typed body changed: %s, %v", body, err)
			}
		})
	}
}

func TestCreateSessionNetworkRulesPreserved(t *testing.T) {
	input := &CreateSessionInput{}
	fixture, err := json.Marshal(fixtureFor(reflect.TypeOf(input)))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(fixture, input); err != nil {
		t.Fatal(err)
	}
	req, _ := testClient("").CreateSessionRequest(input)
	if err := req.Build(); err != nil {
		t.Fatal(err)
	}
	if req.HTTPRequest.Method != "GET" {
		t.Fatalf("CreateSession method changed: %s", req.HTTPRequest.Method)
	}
	// CreateSession uses flattened GET query parameters in this SDK.
	want := map[string]string{
		"AllowEgressAccess":                  "true",
		"EgressDomainRules.Allow.1":          "fixture",
		"EgressDomainRules.Deny.1":           "fixture",
		"EgressDomainRules.Policy":           "fixture",
		"EgressIPRules.Allow.1.Cidrs.1":      "fixture",
		"EgressIPRules.Allow.1.Ports.1.Port": "1",
		"EgressIPRules.Deny.1.Cidrs.1":       "fixture",
		"EgressIPRules.Deny.1.Ports.1.Port":  "1",
		"EgressIPRules.Policy":               "fixture",
		"HttpProxy.Address":                  "fixture",
		"HttpProxy.Headers":                  "fixture",
		"HttpProxy.Mode":                     "fixture",
		"MaxEgressCps":                       "1",
	}
	query := req.HTTPRequest.URL.Query()
	for name, value := range want {
		if actual := query.Get("NetworkRules." + name); actual != value {
			t.Fatalf("NetworkRules.%s changed: %q, want %q", name, actual, value)
		}
	}
	t.Logf("CreateSession GET query: %s", req.HTTPRequest.URL.RawQuery)
}

// Evidence contains only fixture data and the local HTTP exchange, never credentials.
func logJSONEvidence(t *testing.T, req *request.Request, body, reply []byte, output interface{}) {
	t.Helper()
	decoded, err := json.Marshal(output)
	if err != nil {
		t.Fatal(err)
	}
	if len(body) == 0 {
		body = []byte("null")
	}
	record, err := json.Marshal(map[string]interface{}{
		"test": t.Name(), "api": req.Operation.Name, "method": req.HTTPRequest.Method,
		"query": req.HTTPRequest.URL.RawQuery, "request_body": json.RawMessage(body),
		"raw_response": json.RawMessage(reply), "decoded_output": json.RawMessage(decoded),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("EVIDENCE %s", record)
}

func isOptionalArray(field reflect.StructField) bool {
	return field.PkgPath == "" && field.Type.Kind() == reflect.Slice &&
		field.Tag.Get("required") != "true" && !strings.Contains(field.Tag.Get("json"), ",omitempty")
}

func collectArrayModels(typ reflect.Type, models map[reflect.Type]bool) bool {
	if typ.Kind() == reflect.Ptr || typ.Kind() == reflect.Slice {
		return collectArrayModels(typ.Elem(), models)
	}
	if typ.Kind() != reflect.Struct || typ.Implements(modelInterface) {
		return false
	}
	found, local := false, false
	for i := 0; i < typ.NumField(); i++ {
		field := typ.Field(i)
		if field.PkgPath != "" {
			continue
		}
		local = local || isOptionalArray(field)
		found = collectArrayModels(field.Type, models) || found
	}
	if local {
		models[typ] = true
	}
	return found || local
}

func arrayRequests() ([]reflect.Method, map[reflect.Type]bool) {
	client := testClient("")
	clientType := reflect.TypeOf(client)
	models := map[reflect.Type]bool{}
	methods := []reflect.Method{}
	for i := 0; i < clientType.NumMethod(); i++ {
		method := clientType.Method(i)
		if !strings.HasSuffix(method.Name, "Request") || strings.HasSuffix(method.Name, "CommonRequest") ||
			method.Type.NumIn() != 2 || method.Type.NumOut() != 2 ||
			method.Type.In(1).Kind() != reflect.Ptr || method.Type.In(1).Elem().Kind() != reflect.Struct {
			continue
		}
		input := reflect.New(method.Type.In(1).Elem())
		req := method.Func.Call([]reflect.Value{reflect.ValueOf(client), input})[0].Interface().(*request.Request)
		if req.HTTPRequest.Method == "POST" && collectArrayModels(input.Type(), models) {
			methods = append(methods, method)
		}
	}
	return methods, models
}

// Every affected nested model is exercised separately so that omitting its
// containing array cannot conceal a broken nested MarshalJSON implementation.
func TestAllOptionalArrayModels(t *testing.T) {
	methods, models := arrayRequests()
	// Include all generated APIs, including organization members, users and groups.
	if len(methods) != 86 || len(models) != 185 {
		t.Fatalf("array coverage changed: %d APIs, %d models; expected 86/185", len(methods), len(models))
	}
	names := make([]reflect.Type, 0, len(models))
	for typ := range models {
		names = append(names, typ)
	}
	sort.Slice(names, func(i, j int) bool { return names[i].Name() < names[j].Name() })
	fields := 0
	for _, typ := range names {
		t.Run(typ.Name(), func(t *testing.T) {
			for i := 0; i < typ.NumField(); i++ {
				field := typ.Field(i)
				if !isOptionalArray(field) {
					continue
				}
				fields++
				name := strings.Split(field.Tag.Get("json"), ",")[0]
				if name == "" {
					name = field.Name
				}
				for _, mode := range []string{"nil", "empty", "populated"} {
					target := reflect.New(typ)
					value := target.Elem().Field(i)
					if mode == "empty" {
						value.Set(reflect.MakeSlice(field.Type, 0, 0))
					} else if mode == "populated" {
						fixture, _ := json.Marshal([]interface{}{fixtureFor(field.Type.Elem())})
						if err := json.Unmarshal(fixture, value.Addr().Interface()); err != nil {
							t.Fatal(err)
						}
					}
					data, err := json.Marshal(target.Interface())
					if err != nil {
						t.Fatal(err)
					}
					var actual map[string]json.RawMessage
					if err := json.Unmarshal(data, &actual); err != nil {
						t.Fatal(err)
					}
					if mode == "nil" {
						if _, ok := actual[name]; ok {
							t.Fatalf("unset %s retained: %s", name, data)
						}
					} else {
						want, _ := json.Marshal(value.Interface())
						if !bytes.Equal(actual[name], want) {
							t.Fatalf("%s %s lost: %s, want %s", mode, name, actual[name], want)
						}
					}
				}
			}
			// Required arrays retain the generated JSON contract even when nil.
			zero, _ := json.Marshal(reflect.New(typ).Interface())
			var raw map[string]json.RawMessage
			json.Unmarshal(zero, &raw)
			for i := 0; i < typ.NumField(); i++ {
				field := typ.Field(i)
				if field.PkgPath == "" && field.Type.Kind() == reflect.Slice && field.Tag.Get("required") == "true" &&
					!strings.Contains(field.Tag.Get("json"), ",omitempty") && string(raw[field.Name]) != "null" {
					t.Fatalf("required nil array changed: %s, %s", field.Name, zero)
				}
			}
		})
	}
	if fields != 281 {
		t.Fatalf("covered %d optional array fields; expected 281", fields)
	}
	t.Logf("Covered all %d optional arrays in %d models and %d POST APIs (nil/empty/populated)", fields, len(models), len(methods))
}

func setOptionalArrays(value reflect.Value, mode string) {
	if value.Kind() == reflect.Ptr {
		if !value.IsNil() {
			setOptionalArrays(value.Elem(), mode)
		}
		return
	}
	if value.Type().Implements(modelInterface) {
		return
	}
	if value.Kind() == reflect.Struct {
		for i := 0; i < value.NumField(); i++ {
			field := value.Type().Field(i)
			if field.PkgPath != "" {
				continue
			}
			if isOptionalArray(field) && mode == "nil" {
				value.Field(i).Set(reflect.Zero(field.Type))
			} else if isOptionalArray(field) && mode == "empty" {
				value.Field(i).Set(reflect.MakeSlice(field.Type, 0, 0))
			} else {
				setOptionalArrays(value.Field(i), mode)
			}
		}
	} else if value.Kind() == reflect.Slice {
		for i := 0; i < value.Len(); i++ {
			setOptionalArrays(value.Index(i), mode)
		}
	}
}

func TestAllOptionalArrayHTTPRequests(t *testing.T) {
	methods, _ := arrayRequests()
	for _, method := range methods {
		for _, mode := range []string{"nil", "empty", "populated"} {
			t.Run(strings.TrimSuffix(method.Name, "Request")+"/"+mode, func(t *testing.T) {
				input := reflect.New(method.Type.In(1).Elem())
				fixture, _ := json.Marshal(fixtureFor(input.Type()))
				if err := json.Unmarshal(fixture, input.Interface()); err != nil {
					t.Fatal(err)
				}
				setOptionalArrays(input, mode)
				want, err := json.Marshal(input.Interface())
				if err != nil {
					t.Fatal(err)
				}
				reply, _ := json.Marshal(map[string]interface{}{
					"ResponseMetadata": map[string]interface{}{"RequestId": "array-request", "Action": strings.TrimSuffix(method.Name, "Request")},
					"Result":           fixtureFor(method.Type.Out(1)),
				})
				sent := make(chan []byte, 1)
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					body, _ := ioutil.ReadAll(r.Body)
					sent <- body
					w.Header().Set("Content-Type", "application/json")
					w.Write(reply)
				}))
				defer server.Close()
				called := method.Func.Call([]reflect.Value{reflect.ValueOf(testClient(server.URL)), input})
				req := called[0].Interface().(*request.Request)
				if err := req.Send(); err != nil {
					t.Fatal(err)
				}
				actual := <-sent
				if !bytes.Equal(canonical(t, actual), canonical(t, want)) {
					t.Fatalf("%s request body changed: %s, want %s", mode, actual, want)
				}
				if req.HTTPRequest.URL.Query().Get("Action") != strings.TrimSuffix(method.Name, "Request") ||
					req.HTTPRequest.URL.Query().Get("Version") != "2025-10-30" {
					t.Fatal(req.HTTPRequest.URL.RawQuery)
				}
				verifyModels(t, called[1])
				logJSONEvidence(t, req, actual, reply, called[1].Interface())
			})
		}
	}
}

// Exercise every generated typed API through Request.Send, including APIs with
// no hack. The fixture server isolates SDK contracts from cloud permissions.
func TestAllGeneratedAPIHTTPContracts(t *testing.T) {
	clientType := reflect.TypeOf((*AGENTKIT)(nil))
	count := 0
	for i := 0; i < clientType.NumMethod(); i++ {
		method := clientType.Method(i)
		if !strings.HasSuffix(method.Name, "Request") || strings.HasSuffix(method.Name, "CommonRequest") ||
			method.Type.NumIn() != 2 || method.Type.NumOut() != 2 ||
			method.Type.In(1).Kind() != reflect.Ptr || method.Type.In(1).Elem().Kind() != reflect.Struct {
			continue
		}
		count++
		api := strings.TrimSuffix(method.Name, "Request")
		for _, status := range []int{http.StatusOK, http.StatusBadRequest} {
			state := "success"
			if status != http.StatusOK {
				state = "error400"
			}
			t.Run(api+"/"+state, func(t *testing.T) {
				input := reflect.New(method.Type.In(1).Elem())
				data, err := json.Marshal(fixtureFor(input.Type()))
				if err != nil {
					t.Fatal(err)
				}
				if err := json.Unmarshal(data, input.Interface()); err != nil {
					t.Fatal(err)
				}
				result := fixtureFor(method.Type.Out(1))
				meta := map[string]interface{}{"RequestId": "contract-request", "Action": api, "Service": "agentkit", "Version": "2025-10-30"}
				if status != http.StatusOK {
					meta["Error"] = map[string]interface{}{"Code": "InvalidParameter", "Message": "fixture invalid parameter"}
					result = nil
				}
				reply, err := json.Marshal(map[string]interface{}{"ResponseMetadata": meta, "Result": result})
				if err != nil {
					t.Fatal(err)
				}
				sent := make(chan []byte, 1)
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					body, err := ioutil.ReadAll(r.Body)
					if err != nil {
						t.Error(err)
					}
					sent <- body
					if r.URL.Query().Get("Action") != api || r.URL.Query().Get("Version") != "2025-10-30" || r.Header.Get("Authorization") == "" {
						t.Errorf("missing API routing or signature: %s", r.URL.RawQuery)
					}
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(status)
					w.Write(reply)
				}))
				defer server.Close()
				called := method.Func.Call([]reflect.Value{reflect.ValueOf(testClient(server.URL)), input})
				req := called[0].Interface().(*request.Request)
				err = req.Send()
				if status == http.StatusOK && err != nil {
					t.Fatal(err)
				}
				if status != http.StatusOK {
					failure, ok := err.(volcengineerr.RequestFailure)
					if !ok || failure.Code() != "InvalidParameter" || failure.Message() != "fixture invalid parameter" || failure.StatusCode() != status || failure.RequestID() != "contract-request" {
						t.Fatalf("error details changed: %v", err)
					}
				}
				body := <-sent
				if req.HTTPRequest.Method != "GET" {
					want, err := json.Marshal(input.Interface())
					if err != nil || !bytes.Equal(canonical(t, body), canonical(t, want)) {
						t.Fatalf("request fields lost: %s", body)
					}
				} else {
					verifyQueryLeaves(t, input, "", req.HTTPRequest.URL.Query())
				}
				if status == http.StatusOK {
					if req.Metadata.RequestId != "contract-request" {
						t.Fatalf("platform metadata lost: %+v", req.Metadata)
					}
					actual, err := json.Marshal(called[1].Interface())
					if err != nil {
						t.Fatal(err)
					}
					var fields map[string]json.RawMessage
					if err := json.Unmarshal(actual, &fields); err != nil {
						t.Fatal(err)
					}
					platform, _ := called[1].Elem().Type().FieldByName("Metadata")
					name := strings.Split(platform.Tag.Get("json"), ",")[0]
					if name == "" {
						name = "Metadata"
					}
					delete(fields, name)
					actual, _ = json.Marshal(fields)
					want, _ := json.Marshal(result)
					if !bytes.Equal(canonical(t, actual), canonical(t, want)) {
						t.Fatalf("response fields lost: %s; want %s", actual, want)
					}
				}
				logJSONEvidence(t, req, body, reply, called[1].Interface())
			})
		}
	}
	if count != 377 {
		t.Fatalf("expected 377 typed APIs; got %d", count)
	}
	t.Logf("Covered all %d generated APIs with HTTP success and error contracts", count)
}

// Check every nested scalar and populated list element, so a GET request cannot
// pass merely because its top-level identifiers survived serialization.
func verifyQueryLeaves(t *testing.T, value reflect.Value, prefix string, query url.Values) {
	t.Helper()
	for value.Kind() == reflect.Ptr {
		if value.IsNil() {
			return
		}
		value = value.Elem()
	}
	switch value.Kind() {
	case reflect.Struct:
		for i := 0; i < value.NumField(); i++ {
			field := value.Type().Field(i)
			if field.PkgPath != "" || field.Tag.Get("ignore") != "" {
				continue
			}
			name := field.Tag.Get("locationName")
			if name == "" {
				name = field.Name
			}
			if prefix != "" {
				name = prefix + "." + name
			}
			verifyQueryLeaves(t, value.Field(i), name, query)
		}
	case reflect.Slice:
		for i := 0; i < value.Len(); i++ {
			verifyQueryLeaves(t, value.Index(i), prefix+"."+strconv.Itoa(i+1), query)
		}
	case reflect.String, reflect.Bool, reflect.Int, reflect.Int32, reflect.Int64, reflect.Float32, reflect.Float64:
		want, err := json.Marshal(value.Interface())
		if err != nil {
			t.Fatal(err)
		}
		text := string(want)
		if value.Kind() == reflect.String {
			text = value.String()
		}
		if query.Get(prefix) != text {
			t.Fatalf("GET %s lost: %q; want %q", prefix, query.Get(prefix), text)
		}
	}
}

// The TOP change defines Headers as an Object. This generated GET SDK accepts
// its JSON text, so verify the actual query after signing and sending instead
// of treating a successful Go JSON marshal as sufficient evidence.
func TestCreateSession3456NetworkRulesHTTP(t *testing.T) {
	headers := map[string]string{"X-Example": "中文&=+ \"quoted\"", "X-Empty": ""}
	headersJSON, err := json.Marshal(headers)
	if err != nil {
		t.Fatal(err)
	}
	full := &NetworkRulesForCreateSessionInput{}
	rulesJSON := `{"AllowEgressAccess":false,"MaxEgressCps":4294967295,"EgressDomainRules":{"Policy":"DenyOverrides","Allow":["api.example.com","中文.example"],"Deny":["blocked.example.com"]},"EgressIPRules":{"Policy":"AllowOverrides","Allow":[{"Cidrs":["192.0.2.10/32"],"Ports":[{"Protocol":"TCP","Port":443,"EndPort":443}]}],"Deny":[{"Cidrs":["198.51.100.20/32"],"Ports":[{"Protocol":"UDP","Port":53,"EndPort":53}]}]}}`
	if err := json.Unmarshal([]byte(rulesJSON), full); err != nil {
		t.Fatal(err)
	}
	full.SetHttpProxy((&HttpProxyForCreateSessionInput{}).
		SetAddress("http://proxy.example.com:3128").SetMode("TCP-80-443").SetHeaders(string(headersJSON)))
	cases := []struct {
		name  string
		rules *NetworkRulesForCreateSessionInput
	}{
		{"network_rules_omitted", nil},
		{"empty_rules", &NetworkRulesForCreateSessionInput{}},
		{"egress_false", (&NetworkRulesForCreateSessionInput{}).SetAllowEgressAccess(false)},
		{"egress_true", (&NetworkRulesForCreateSessionInput{}).SetAllowEgressAccess(true)},
		{"cps_zero", (&NetworkRulesForCreateSessionInput{}).SetMaxEgressCps(0)},
		{"cps_int32_max", (&NetworkRulesForCreateSessionInput{}).SetMaxEgressCps(2147483647)},
		{"cps_above_int32", (&NetworkRulesForCreateSessionInput{}).SetMaxEgressCps(2147483648)},
		{"cps_uint32_max", (&NetworkRulesForCreateSessionInput{}).SetMaxEgressCps(4294967295)},
		{"proxy_headers_omitted", (&NetworkRulesForCreateSessionInput{}).
			SetHttpProxy((&HttpProxyForCreateSessionInput{}).SetAddress("http://proxy.example.com:3128"))},
		{"proxy_headers_empty_object", (&NetworkRulesForCreateSessionInput{}).
			SetHttpProxy((&HttpProxyForCreateSessionInput{}).SetAddress("http://proxy.example.com:3128").SetHeaders("{}"))},
		{"proxy_headers_special_characters", (&NetworkRulesForCreateSessionInput{}).
			SetHttpProxy((&HttpProxyForCreateSessionInput{}).SetAddress("http://proxy.example.com:3128").SetHeaders(string(headersJSON)))},
		{"full_network_rules", full},
	}
	for _, tc := range cases {
		for _, status := range []int{http.StatusOK, http.StatusBadRequest} {
			state := "success"
			if status != http.StatusOK {
				state = "error400"
			}
			t.Run(tc.name+"/"+state, func(t *testing.T) {
				input := (&CreateSessionInput{}).SetToolId("fixture-tool").SetTtl(1800).
					SetTtlUnit("second").SetUserSessionId("fixture-session").SetNetworkRules(tc.rules)
				meta := map[string]interface{}{"RequestId": "create-session-fixture-request",
					"Action": "CreateSession", "Version": "2025-10-30"}
				if status != http.StatusOK {
					meta["Error"] = map[string]interface{}{"Code": "InvalidParameter", "Message": "fixture invalid network rules"}
				}
				result := map[string]interface{}{"SessionId": "fixture-session",
					"UserSessionId": "fixture-session", "Endpoint": "https://session.example.com",
					"InternalEndpoint": "https://session.internal.example.com"}
				reply, err := json.Marshal(map[string]interface{}{"ResponseMetadata": meta, "Result": result})
				if err != nil {
					t.Fatal(err)
				}
				sent := make(chan []byte, 1)
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					body, err := ioutil.ReadAll(r.Body)
					if err != nil {
						t.Error(err)
					}
					sent <- body
					if r.Method != "GET" || len(body) != 0 || r.URL.Query().Get("Action") != "CreateSession" ||
						r.URL.Query().Get("Version") != "2025-10-30" || r.Header.Get("Authorization") == "" {
						t.Errorf("method, route, signature or GET body changed: %s", r.URL.RawQuery)
					}
					verifyQueryLeaves(t, reflect.ValueOf(input), "", r.URL.Query())
					query := r.URL.Query()
					if len(query["NetworkRules.AllowEgressAccess.Value"]) != 0 {
						t.Error("obsolete nested AllowEgressAccess.Value emitted")
					}
					for key := range query {
						if strings.HasPrefix(key, "NetworkRules.HttpProxy.Headers.") {
							t.Errorf("obsolete header array emitted: %s", key)
						}
					}
					if tc.rules == nil {
						for key := range query {
							if strings.HasPrefix(key, "NetworkRules.") {
								t.Errorf("omitted NetworkRules emitted: %s", key)
							}
						}
					} else {
						if tc.rules.AllowEgressAccess == nil && len(query["NetworkRules.AllowEgressAccess"]) != 0 {
							t.Error("unset AllowEgressAccess emitted")
						}
						if tc.rules.MaxEgressCps == nil && len(query["NetworkRules.MaxEgressCps"]) != 0 {
							t.Error("unset MaxEgressCps emitted")
						}
						if proxy := tc.rules.HttpProxy; proxy != nil {
							if proxy.Headers == nil {
								if len(query["NetworkRules.HttpProxy.Headers"]) != 0 {
									t.Error("unset proxy Headers emitted")
								}
							} else {
								// No double JSON quoting or loss of &, =, +, Unicode.
								var decoded map[string]string
								if err := json.Unmarshal([]byte(query.Get("NetworkRules.HttpProxy.Headers")), &decoded); err != nil {
									t.Errorf("Headers JSON object text changed: %v", err)
								}
								want := map[string]string{}
								if *proxy.Headers != "{}" {
									want = headers
								}
								if !reflect.DeepEqual(decoded, want) {
									t.Errorf("proxy header members changed: %#v", decoded)
								}
							}
						}
					}
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(status)
					w.Write(reply)
				}))
				defer server.Close()
				req, out := testClient(server.URL).CreateSessionRequest(input)
				err = req.Send()
				if status == http.StatusOK {
					if err != nil {
						t.Fatal(err)
					}
					if out.Metadata == nil || out.Metadata.RequestId != "create-session-fixture-request" ||
						out.SessionId == nil || *out.SessionId != "fixture-session" ||
						out.Endpoint == nil || *out.Endpoint != "https://session.example.com" ||
						out.InternalEndpoint == nil || *out.InternalEndpoint != "https://session.internal.example.com" {
						t.Fatalf("CreateSession response fields lost: %+v", out)
					}
				} else {
					failure, ok := err.(volcengineerr.RequestFailure)
					if !ok || failure.Code() != "InvalidParameter" || failure.Message() != "fixture invalid network rules" ||
						failure.StatusCode() != status || failure.RequestID() != "create-session-fixture-request" {
						t.Fatalf("CreateSession error contract changed: %v", err)
					}
				}
				logJSONEvidence(t, req, <-sent, reply, out)
			})
		}
	}
}

// Older nested boolean/header array JSON no longer matches the generated Go
// model. These are decoding checks, not claims about cloud-side validation.
func TestCreateSession3456ModelBoundaries(t *testing.T) {
	for _, raw := range []string{
		`{"NetworkRules":{"AllowEgressAccess":{"Value":false}}}`,
		`{"NetworkRules":{"HttpProxy":{"Headers":[{"Key":"X-Example","Value":"sample"}]}}}`,
		`{"NetworkRules":{"HttpProxy":{"Headers":{"X-Example":"sample"}}}}`,
	} {
		t.Run(raw, func(t *testing.T) {
			if err := json.Unmarshal([]byte(raw), &CreateSessionInput{}); err == nil {
				t.Fatal("expected obsolete/direct-object JSON to be rejected by the GET SDK model")
			}
		})
	}
	var input CreateSessionInput
	if err := json.Unmarshal([]byte(`{"NetworkRules":{"AllowEgressAccess":false,"MaxEgressCps":4294967295,"HttpProxy":{"Headers":"{\"X-Example\":\"sample\"}"}}}`), &input); err != nil {
		t.Fatal(err)
	}
	if input.NetworkRules.AllowEgressAccess == nil || *input.NetworkRules.AllowEgressAccess ||
		input.NetworkRules.MaxEgressCps == nil || *input.NetworkRules.MaxEgressCps != 4294967295 {
		t.Fatalf("boolean or int64 input lost: %+v", input.NetworkRules)
	}
}
