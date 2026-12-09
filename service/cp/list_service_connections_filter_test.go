package cp_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/volcengine/volcengine-go-sdk/service/cp"
	"github.com/volcengine/volcengine-go-sdk/volcengine"
	"github.com/volcengine/volcengine-go-sdk/volcengine/session"
)

func TestListServiceConnectionsFilterIDsOnWire(t *testing.T) {
	client := cp.New(session.Must(session.NewSession(volcengine.NewConfig().WithRegion("cn-beijing").WithEndpoint("https://example.invalid"))))
	for _, tc := range []struct {
		name string
		ids  []string
	}{
		{"unset", nil},
		{"empty", []string{}},
		{"one", []string{"my_service_connection"}},
		{"two", []string{"my_service_connection", "backup_service_connection"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			filter := new(cp.FilterForListServiceConnectionsInput).SetName("my")
			if tc.ids != nil {
				filter.SetIds(volcengine.StringSlice(tc.ids))
			}
			req, _ := client.ListServiceConnectionsRequest(new(cp.ListServiceConnectionsInput).SetFilter(filter))
			if err := req.Build(); err != nil {
				t.Fatal(err)
			}
			var wire struct{ Filter map[string]json.RawMessage }
			if err := json.NewDecoder(req.Body).Decode(&wire); err != nil {
				t.Fatal(err)
			}
			if string(wire.Filter["Name"]) != `"my"` {
				t.Fatal("neighboring Name filter lost")
			}
			raw, present := wire.Filter["Ids"]
			if len(tc.ids) == 0 {
				if present {
					t.Errorf("empty Ids should be omitted, got %s", raw)
				}
				return
			}
			var got []string
			if !present || json.Unmarshal(raw, &got) != nil || !reflect.DeepEqual(got, tc.ids) {
				t.Errorf("wire Filter.Ids = %s, want array %v", raw, tc.ids)
			}
		})
	}
}
