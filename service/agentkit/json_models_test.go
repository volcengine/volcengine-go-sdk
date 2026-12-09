package agentkit

import (
	"bytes"
	"encoding/json"
	"io/ioutil"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/volcengine/volcengine-go-sdk/volcengine"
	"github.com/volcengine/volcengine-go-sdk/volcengine/credentials"
	"github.com/volcengine/volcengine-go-sdk/volcengine/request"
	"github.com/volcengine/volcengine-go-sdk/volcengine/response"
	"github.com/volcengine/volcengine-go-sdk/volcengine/session"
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
	if len(models) != 200 || len(methods) != 41 {
		t.Fatalf("coverage changed: %d models, %d APIs; expected 200/41", len(models), len(methods))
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
				if actual := <-sent; !bytes.Equal(canonical(t, actual), canonical(t, want)) {
					t.Fatalf("sent body lost fields: %s", actual)
				}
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
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.Write(reply)
			}))
			defer server.Close()
			called := method.Func.Call([]reflect.Value{reflect.ValueOf(testClient(server.URL)), input})
			req := called[0].Interface().(*request.Request)
			if err := req.Send(); err != nil {
				t.Fatal(err)
			}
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
		"AllowEgressAccess.Value":            "true",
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
}
