package document

import (
	"encoding/json"
	"fmt"
	"reflect"
)

// --- reflection helpers ---

func collectionEntities(document any, mapKey string) (map[string]json.RawMessage, error) {
	value := reflect.ValueOf(document)
	if value.Kind() == reflect.Pointer {
		value = value.Elem()
	}
	if value.Kind() != reflect.Struct {
		return nil, fmt.Errorf("document is not a struct")
	}
	field := value.FieldByName(mapKey)
	if !field.IsValid() {
		return nil, fmt.Errorf("document has no field %s", mapKey)
	}
	if field.Kind() != reflect.Map {
		return nil, fmt.Errorf("field %s is not a map", mapKey)
	}
	if field.Type().Key().Kind() != reflect.String {
		return nil, fmt.Errorf("field %s must have string keys", mapKey)
	}
	if !field.CanInterface() {
		return nil, fmt.Errorf("field %s cannot be read", mapKey)
	}
	result := make(map[string]json.RawMessage, field.Len())
	iterator := field.MapRange()
	for iterator.Next() {
		raw, err := json.Marshal(iterator.Value().Interface())
		if err != nil {
			return nil, err
		}
		result[iterator.Key().String()] = raw
	}
	return result, nil
}

func setCollectionEntities(document any, mapKey string, entities map[string]json.RawMessage) error {
	value := reflect.ValueOf(document)
	if value.Kind() != reflect.Pointer || value.Elem().Kind() != reflect.Struct {
		return fmt.Errorf("document must be a pointer to struct")
	}
	field := value.Elem().FieldByName(mapKey)
	if !field.IsValid() {
		return fmt.Errorf("document has no field %s", mapKey)
	}
	if field.Kind() != reflect.Map {
		return fmt.Errorf("field %s is not a map", mapKey)
	}
	if field.Type().Key().Kind() != reflect.String {
		return fmt.Errorf("field %s must have string keys", mapKey)
	}
	if !field.CanSet() {
		return fmt.Errorf("field %s cannot be set", mapKey)
	}
	if field.IsNil() {
		field.Set(reflect.MakeMap(field.Type()))
	}
	elementType := field.Type().Elem()
	for id, raw := range entities {
		element := reflect.New(elementType)
		if err := json.Unmarshal(raw, element.Interface()); err != nil {
			return err
		}
		field.SetMapIndex(reflect.ValueOf(id).Convert(field.Type().Key()), element.Elem())
	}
	return nil
}
