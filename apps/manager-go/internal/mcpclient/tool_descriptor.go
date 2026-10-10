package mcpclient

import (
	"bytes"
	"encoding/json"
)

func (t *Tool) UnmarshalJSON(data []byte) error {
	type wireTool Tool
	var typed wireTool
	if err := json.Unmarshal(data, &typed); err != nil {
		return err
	}
	var descriptor map[string]json.RawMessage
	if err := json.Unmarshal(data, &descriptor); err != nil {
		return err
	}
	decoded := Tool(typed)
	decoded.descriptor = descriptor
	decoded.descriptorValues = make(map[string]json.RawMessage, 7)
	for _, field := range decoded.descriptorFields() {
		value, err := json.Marshal(field.value)
		if err != nil {
			return err
		}
		decoded.descriptorValues[field.name] = value
	}
	*t = decoded
	return nil
}

func (t Tool) MarshalJSON() ([]byte, error) {
	if t.descriptor == nil {
		type wireTool Tool
		return json.Marshal(wireTool(t))
	}
	descriptor := make(map[string]json.RawMessage, len(t.descriptor))
	for name, value := range t.descriptor {
		descriptor[name] = value
	}
	for _, field := range t.descriptorFields() {
		if _, existed := descriptor[field.name]; !existed && !field.present {
			continue
		}
		value, err := json.Marshal(field.value)
		if err != nil {
			return nil, err
		}
		if _, existed := descriptor[field.name]; existed && bytes.Equal(value, t.descriptorValues[field.name]) {
			continue
		}
		descriptor[field.name] = value
	}
	return json.Marshal(descriptor)
}

type toolDescriptorField struct {
	name    string
	value   any
	present bool
}

func (t Tool) descriptorFields() []toolDescriptorField {
	return []toolDescriptorField{
		{name: "name", value: t.Name, present: true},
		{name: "title", value: t.Title, present: t.Title != ""},
		{name: "description", value: t.Description, present: t.Description != ""},
		{name: "inputSchema", value: t.InputSchema, present: len(t.InputSchema) != 0},
		{name: "outputSchema", value: t.OutputSchema, present: len(t.OutputSchema) != 0},
		{name: "annotations", value: t.Annotations, present: len(t.Annotations) != 0},
		{name: "_meta", value: t.Meta, present: len(t.Meta) != 0},
	}
}
