package agentkit

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
)

// JSONValue preserves fields whose API schema does not enumerate their members.
// Value can be an object, an array, or a scalar (for example, Model can be a
// string). Numbers decoded from JSON are json.Number, avoiding float64 rounding.
// A zero value encodes as {} for compatibility with the generated empty models.
// To explicitly encode null, use SetValue(nil) or unmarshal the JSON value null.
//
// Example:
//
//	input.SetMetadata(&MetadataForCreateAgentInput{
//	    JSONValue: JSONValue{Value: map[string]interface{}{"owner": "example"}},
//	})
type JSONValue struct {
	Value interface{} `json:"-"`
	set   bool
}

// SetValue sets the complete JSON value, including an explicit null.
func (v *JSONValue) SetValue(value interface{}) {
	v.Value = value
	v.set = true
}

func (v JSONValue) MarshalJSON() ([]byte, error) {
	if v.Value == nil && !v.set {
		return []byte("{}"), nil
	}
	return json.Marshal(v.Value)
}

func (v *JSONValue) UnmarshalJSON(data []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var value interface{}
	if err := decoder.Decode(&value); err != nil {
		return err
	}
	if err := decoder.Decode(new(interface{})); err != io.EOF {
		if err == nil {
			return errors.New("multiple JSON values")
		}
		return err
	}
	v.Value, v.set = value, true
	return nil
}

type jsonModel interface {
	json.Marshaler
	agentkitJSON()
}

// The private marker identifies generated opaque models for coverage checks.
func (v JSONValue) agentkitJSON() {}
