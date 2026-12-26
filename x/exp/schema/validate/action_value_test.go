package validate_test

import (
	"testing"

	"github.com/cedar-policy/cedar-go"
	"github.com/cedar-policy/cedar-go/internal/testutil"
	"github.com/cedar-policy/cedar-go/types"
	"github.com/cedar-policy/cedar-go/x/exp/schema"
	"github.com/cedar-policy/cedar-go/x/exp/schema/validate"
)

func TestActionTypedValuesRejectUndeclaredActions(t *testing.T) {
	t.Parallel()

	schemaSrc := `
entity Staff {
	primary: Action,
	grants: Set<Action>,
} tags Action;
entity Doc;
action "read" appliesTo {
	principal: Staff,
	resource: Doc,
	context: { via: Action },
};
namespace NS {
	entity Member {
		op: NS::Action,
	};
	action "view" appliesTo {
		principal: Member,
		resource: Doc,
	};
}
`
	var s schema.Schema
	testutil.OK(t, s.UnmarshalCedar([]byte(schemaSrc)))
	rs, err := s.Resolve()
	testutil.OK(t, err)

	readAction := types.NewEntityUID("Action", "read")
	deleteAction := types.NewEntityUID("Action", "delete")
	nsView := types.NewEntityUID("NS::Action", "view")
	nsDrop := types.NewEntityUID("NS::Action", "drop")
	staffUID := types.NewEntityUID("Staff", "s1")
	docUID := types.NewEntityUID("Doc", "d1")
	memberUID := types.NewEntityUID("NS::Member", "m1")

	for _, mode := range []struct {
		name string
		opts []validate.Option
	}{
		{name: "strict", opts: []validate.Option{validate.WithStrict()}},
		{name: "permissive", opts: []validate.Option{validate.WithPermissive()}},
	} {
		t.Run(mode.name, func(t *testing.T) {
			t.Parallel()
			v := validate.New(rs, mode.opts...)

			validStaff := types.Entity{
				UID:        staffUID,
				Attributes: types.NewRecord(types.RecordMap{"primary": readAction, "grants": types.NewSet(readAction)}),
				Tags:       types.NewRecord(types.RecordMap{"allowed": readAction}),
			}
			validDoc := types.Entity{UID: docUID}
			validMember := types.Entity{
				UID:        memberUID,
				Attributes: types.NewRecord(types.RecordMap{"op": nsView}),
			}
			testutil.OK(t, v.Entities(types.EntityMap{staffUID: validStaff, docUID: validDoc, memberUID: validMember}))

			badAttr := validStaff
			badAttr.Attributes = types.NewRecord(types.RecordMap{"primary": deleteAction, "grants": types.NewSet(readAction)})
			if err := v.Entity(badAttr); err == nil {
				t.Fatal("expected error for undeclared action in attribute")
			}

			badSet := validStaff
			badSet.Attributes = types.NewRecord(types.RecordMap{"primary": readAction, "grants": types.NewSet(deleteAction)})
			if err := v.Entity(badSet); err == nil {
				t.Fatal("expected error for undeclared action in set attribute")
			}

			badTag := validStaff
			badTag.Tags = types.NewRecord(types.RecordMap{"allowed": deleteAction})
			if err := v.Entity(badTag); err == nil {
				t.Fatal("expected error for undeclared action in tag")
			}

			badNS := types.Entity{
				UID:        memberUID,
				Attributes: types.NewRecord(types.RecordMap{"op": nsDrop}),
			}
			if err := v.Entity(badNS); err == nil {
				t.Fatal("expected error for undeclared namespaced action in attribute")
			}

			// Entities() flattens semantic failures to the conformance error.
			if err := v.Entities(types.EntityMap{staffUID: badAttr}); err == nil || err.Error() != "entity does not conform to the schema" {
				t.Fatalf("expected conformance error, got %v", err)
			}

			validReq := cedar.Request{
				Principal: staffUID,
				Action:    readAction,
				Resource:  docUID,
				Context:   types.NewRecord(types.RecordMap{"via": readAction}),
			}
			testutil.OK(t, v.Request(validReq))

			badReq := validReq
			badReq.Context = types.NewRecord(types.RecordMap{"via": deleteAction})
			if err := v.Request(badReq); err == nil {
				t.Fatal("expected error for undeclared action in request context")
			}
		})
	}
}
