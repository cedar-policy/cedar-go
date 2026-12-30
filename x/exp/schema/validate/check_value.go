package validate

import (
	"fmt"

	"github.com/cedar-policy/cedar-go/types"
	"github.com/cedar-policy/cedar-go/x/exp/schema/resolved"
)

// entityDeserError marks an error as a deserialization error (structural type mismatch)
// vs a conformance error (semantic type mismatch within the same structural category).
type entityDeserError struct{ msg string }

func (e *entityDeserError) Error() string { return e.msg }

func newDeserError(msg string) error { return &entityDeserError{msg: msg} }

// undeclaredActionError reports an action entity UID in a value that isn't
// declared in the schema.
type undeclaredActionError struct{ uid types.EntityUID }

func (e *undeclaredActionError) Error() string {
	return fmt.Sprintf("found action entity `%s`, but it was not declared as an action in the schema", e.uid)
}

// checkValue validates that a runtime value matches the expected schema type.
func (v *Validator) checkValue(val types.Value, expected resolved.IsType) error {
	switch expected := expected.(type) {
	case resolved.StringType:
		if _, ok := val.(types.String); !ok {
			return fmt.Errorf("expected String, got %T", val)
		}
	case resolved.LongType:
		if _, ok := val.(types.Long); !ok {
			return fmt.Errorf("expected Long, got %T", val)
		}
	case resolved.BoolType:
		if _, ok := val.(types.Boolean); !ok {
			return fmt.Errorf("expected Boolean, got %T", val)
		}
	case resolved.EntityType:
		uid, ok := val.(types.EntityUID)
		if !ok {
			return newDeserError(fmt.Sprintf("expected EntityUID, got %T", val))
		}
		if uid.Type != types.EntityType(expected) {
			return fmt.Errorf("expected entity type %q, got %q", expected, uid.Type)
		}
		if isActionEntity(uid.Type) {
			if _, ok := v.schema.Actions[uid]; !ok {
				return &undeclaredActionError{uid: uid}
			}
		}
		if enum, ok := v.schema.Enums[uid.Type]; ok {
			return enum.Validate(uid)
		}
	case resolved.SetType:
		set, ok := val.(types.Set)
		if !ok {
			return newDeserError(fmt.Sprintf("expected Set, got %T", val))
		}
		for elem := range set.All() {
			if err := v.checkValue(elem, expected.Element); err != nil {
				return fmt.Errorf("set element: %w", err)
			}
		}
	case resolved.RecordType:
		rec, ok := val.(types.Record)
		if !ok {
			return newDeserError(fmt.Sprintf("expected Record, got %T", val))
		}
		return v.checkRecord(rec, expected)
	case resolved.ExtensionType:
		return checkExtensionValue(val, expected)
	}
	return nil
}

// checkRecord validates a record against a record schema type.
func (v *Validator) checkRecord(rec types.Record, expected resolved.RecordType) error {
	// Check all required attributes are present
	for name, attr := range expected {
		val, ok := rec.Get(name)
		if !ok {
			if !attr.Optional {
				return fmt.Errorf("missing required attribute %q", name)
			}
			continue
		}
		if err := v.checkValue(val, attr.Type); err != nil {
			return fmt.Errorf("attribute %q: %w", name, err)
		}
	}

	// Check for unexpected attributes (closed record)
	for k := range rec.All() {
		if _, ok := expected[k]; !ok {
			return newDeserError(fmt.Sprintf("unexpected attribute %q", k))
		}
	}
	return nil
}

// checkExtensionValue checks that a value matches an extension type.
func checkExtensionValue(v types.Value, expected resolved.ExtensionType) error {
	switch expected {
	case "ipaddr":
		if _, ok := v.(types.IPAddr); !ok {
			return extensionMismatchError("IPAddr", v)
		}
	case "decimal":
		if _, ok := v.(types.Decimal); !ok {
			return extensionMismatchError("Decimal", v)
		}
	case "datetime":
		if _, ok := v.(types.Datetime); !ok {
			return extensionMismatchError("Datetime", v)
		}
	case "duration":
		if _, ok := v.(types.Duration); !ok {
			return extensionMismatchError("Duration", v)
		}
	}
	return nil
}

// extensionMismatchError returns the appropriate error type based on whether the
// actual value is an extension type (conformance error) or not (deserialization error).
func extensionMismatchError(expected string, v types.Value) error {
	msg := fmt.Sprintf("expected %s, got %T", expected, v)
	// If the actual value is also an extension type, it's a conformance error
	// (the JSON had the right __extn shape, just wrong fn).
	switch v.(type) {
	case types.IPAddr, types.Decimal, types.Datetime, types.Duration:
		return fmt.Errorf("%s", msg)
	}
	// Otherwise it's a deserialization error (JSON was wrong structural type).
	return newDeserError(msg)
}
