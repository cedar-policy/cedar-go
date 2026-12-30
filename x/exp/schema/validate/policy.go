package validate

import (
	"errors"
	"fmt"
	"slices"

	"github.com/cedar-policy/cedar-go/types"
	"github.com/cedar-policy/cedar-go/x/exp/ast"
	"github.com/cedar-policy/cedar-go/x/exp/schema/resolved"
)

// typeIncompatError represents a type incompatibility error that should NOT get
// the "for policy `policyN`, " prefix. Rust emits these as standalone messages.
type typeIncompatError struct{ msg string }

func (e *typeIncompatError) Error() string { return e.msg }

// unsafeTagAccessError carries structured metadata for dynamic tag-key
// diagnostics so callers do not need to parse Error() text.
type unsafeTagAccessError struct {
	msg           string
	usesPrincipal bool
	usesResource  bool
}

func (e *unsafeTagAccessError) Error() string { return e.msg }

// Policy validates a policy against the schema, performing scope validation
// and expression type checking.
func (v *Validator) Policy(policyID string, policy *ast.Policy) error {
	var errs []error

	// RBAC scope validation
	principalTypes, err := v.validatePrincipalScope(policy.Principal)
	if err != nil {
		errs = append(errs, flattenErrors(err)...)
	}

	// Validate action scope
	actionUIDs, err := v.validateAndGetActionUIDs(policy.Action)
	if err != nil {
		errs = append(errs, flattenErrors(err)...)
	}

	resourceTypes, err := v.validateResourceScope(policy.Resource)
	if err != nil {
		errs = append(errs, flattenErrors(err)...)
	}

	errs = append(errs, v.validateEnumEntities(policy)...)

	// Check action application
	actionAppErr := v.validateActionApplication(principalTypes, resourceTypes, actionUIDs)
	if actionAppErr != nil {
		errs = append(errs, actionAppErr)
	}

	// Expression type checking
	allEnvs := v.generateRequestEnvs()
	envs := v.filterEnvsForPolicy(allEnvs, principalTypes, resourceTypes, actionUIDs)

	// In strict mode, empty action set scopes always report this error.
	if v.strict {
		if sc, ok := policy.Action.(ast.ScopeTypeInSet); ok && len(sc.Entities) == 0 {
			errs = append(errs, fmt.Errorf("empty set literals are forbidden in policies"))
		}
	}

	if len(envs) > 0 {
		// In permissive mode, if action applicability already failed, Rust does
		// not typecheck policy conditions.
		if len(policy.Conditions) > 0 && (v.strict || actionAppErr == nil) {
			if err := v.typecheckConditions(envs, policy.Conditions); err != nil {
				errs = append(errs, flattenErrors(err)...)
			}
		}
	}

	if len(errs) == 0 {
		return nil
	}

	// Prefix each error with "for policy `policyN`, " except type incompatibility errors
	var result []error
	for _, e := range errs {
		var tie *typeIncompatError
		var iee *resolved.InvalidEnumEntityError
		if errors.As(e, &tie) || policyID == "" {
			result = append(result, e)
		} else if errors.As(e, &iee) {
			result = append(result, fmt.Errorf("for policy `%s`: %w", policyID, e))
		} else {
			result = append(result, fmt.Errorf("for policy `%s`, %s", policyID, e.Error()))
		}
	}
	return errors.Join(result...)
}

// flattenErrors recursively unwraps joined errors into a flat list.
func flattenErrors(err error) []error {
	if ue, ok := err.(interface{ Unwrap() []error }); ok {
		var result []error
		for _, e := range ue.Unwrap() {
			result = append(result, flattenErrors(e)...)
		}
		return result
	}
	return []error{err}
}

// validatePrincipalScope validates the principal scope and returns the entity types it constrains to.
func (v *Validator) validatePrincipalScope(scope ast.IsPrincipalScopeNode) ([]types.EntityType, error) {
	switch sc := scope.(type) {
	case ast.ScopeTypeAll:
		return nil, nil
	case ast.ScopeTypeEq:
		entityTypes, err := v.validateScopeEntity(sc.Entity)
		if err != nil {
			return []types.EntityType{}, err
		}
		return entityTypes, nil
	case ast.ScopeTypeIn:
		_, err := v.validateScopeEntity(sc.Entity)
		if err != nil {
			return []types.EntityType{}, err
		}
		return v.getEntityTypesIn(sc.Entity.Type), nil
	case ast.ScopeTypeIs:
		entityTypes, err := v.validateScopeType(sc.Type)
		if err != nil {
			return []types.EntityType{}, err
		}
		return entityTypes, nil
	case ast.ScopeTypeIsIn:
	}
	isIn := scope.(ast.ScopeTypeIsIn)
	entityTypes, err := v.validateScopeType(isIn.Type)
	if err != nil {
		return []types.EntityType{}, err
	}
	if _, err := v.validateScopeEntity(isIn.Entity); err != nil {
		return []types.EntityType{}, err
	}
	typesIn := v.getEntityTypesIn(isIn.Entity.Type)
	if slices.Contains(typesIn, isIn.Type) {
		return entityTypes, nil
	}
	return []types.EntityType{}, nil
}

// validateAndGetActionUIDs validates that actions in the scope exist in the schema.
func (v *Validator) validateAndGetActionUIDs(scope ast.IsActionScopeNode) ([]types.EntityUID, error) {
	var errs []error
	var actionUIDs []types.EntityUID

	switch sc := scope.(type) {
	case ast.ScopeTypeAll:
		return nil, nil
	case ast.ScopeTypeEq:
		if _, ok := v.schema.Actions[sc.Entity]; !ok {
			errs = append(errs, fmt.Errorf("unrecognized action `%s`", sc.Entity))
		}
		actionUIDs = []types.EntityUID{sc.Entity}
	case ast.ScopeTypeIn:
		if _, ok := v.schema.Actions[sc.Entity]; !ok {
			errs = append(errs, fmt.Errorf("unrecognized action `%s`", sc.Entity))
		}
		actionUIDs = v.getActionsInSet([]types.EntityUID{sc.Entity})
	case ast.ScopeTypeInSet:
		for _, uid := range sc.Entities {
			if _, ok := v.schema.Actions[uid]; !ok {
				errs = append(errs, fmt.Errorf("unrecognized action `%s`", uid))
			}
		}
		actionUIDs = v.getActionsInSet(sc.Entities)
	}

	return actionUIDs, errors.Join(errs...)
}

// validateResourceScope validates the resource scope and returns the entity types it constrains to.
func (v *Validator) validateResourceScope(scope ast.IsResourceScopeNode) ([]types.EntityType, error) {
	switch sc := scope.(type) {
	case ast.ScopeTypeAll:
		return nil, nil
	case ast.ScopeTypeEq:
		entityTypes, err := v.validateScopeEntity(sc.Entity)
		if err != nil {
			return []types.EntityType{}, err
		}
		return entityTypes, nil
	case ast.ScopeTypeIn:
		_, err := v.validateScopeEntity(sc.Entity)
		if err != nil {
			return []types.EntityType{}, err
		}
		return v.getEntityTypesIn(sc.Entity.Type), nil
	case ast.ScopeTypeIs:
		entityTypes, err := v.validateScopeType(sc.Type)
		if err != nil {
			return []types.EntityType{}, err
		}
		return entityTypes, nil
	case ast.ScopeTypeIsIn:
	}
	isIn := scope.(ast.ScopeTypeIsIn)
	entityTypes, err := v.validateScopeType(isIn.Type)
	if err != nil {
		return []types.EntityType{}, err
	}
	if _, err := v.validateScopeEntity(isIn.Entity); err != nil {
		return []types.EntityType{}, err
	}
	typesIn := v.getEntityTypesIn(isIn.Entity.Type)
	if slices.Contains(typesIn, isIn.Type) {
		return entityTypes, nil
	}
	return []types.EntityType{}, nil
}

func (v *Validator) validateScopeEntity(uid types.EntityUID) ([]types.EntityType, error) {
	et := uid.Type
	if v.isKnownEntityType(et) {
		return []types.EntityType{et}, nil
	}
	if isActionEntity(et) {
		if _, ok := v.schema.Actions[uid]; ok {
			return []types.EntityType{et}, nil
		}
	}
	return nil, fmt.Errorf("unrecognized entity type `%s`", et)
}

func (v *Validator) validateScopeType(et types.EntityType) ([]types.EntityType, error) {
	if v.isKnownEntityType(et) {
		return []types.EntityType{et}, nil
	}
	return nil, fmt.Errorf("unrecognized entity type `%s`", et)
}

// validateActionApplication checks that at least one action's AppliesTo intersects
// the policy's principal AND resource constraints.
func (v *Validator) validateActionApplication(principalTypes, resourceTypes []types.EntityType, actionUIDs []types.EntityUID) error {
	if principalTypes == nil && resourceTypes == nil && actionUIDs == nil {
		return nil
	}

	var actions []resolved.Action
	hasUnknownAction := false
	if actionUIDs == nil {
		for _, a := range v.schema.Actions {
			actions = append(actions, a)
		}
	} else {
		for _, uid := range actionUIDs {
			if a, ok := v.schema.Actions[uid]; ok {
				actions = append(actions, a)
			} else {
				hasUnknownAction = true
			}
		}
	}

	if hasUnknownAction {
		return fmt.Errorf("unable to find an applicable action given the policy scope constraints")
	}

	for _, action := range actions {
		if action.AppliesTo != nil {
			principalMatch := principalTypes == nil
			if !principalMatch {
				for _, pt := range principalTypes {
					if slices.Contains(action.AppliesTo.Principals, pt) {
						principalMatch = true
						break
					}
				}
			}
			resourceMatch := resourceTypes == nil
			if !resourceMatch {
				for _, rt := range resourceTypes {
					if slices.Contains(action.AppliesTo.Resources, rt) {
						resourceMatch = true
						break
					}
				}
			}
			if principalMatch && resourceMatch {
				return nil
			}
		}
	}

	return fmt.Errorf("unable to find an applicable action given the policy scope constraints")
}

func (v *Validator) getActionsInSet(uids []types.EntityUID) []types.EntityUID {
	result := make([]types.EntityUID, 0, len(uids))
	for _, uid := range uids {
		result = append(result, uid)
		for aUID := range v.schema.Actions {
			if aUID == uid {
				continue
			}
			if v.isActionDescendant(aUID, uid) {
				result = append(result, aUID)
			}
		}
	}
	return result
}

// isActionDescendant returns true if actionUID lists ancestorUID (directly or
// transitively) in its parents.
//
// The walk tracks visited actions for the same reason as
// Validator.isEntityDescendant. Cyclic action hierarchies are rejected at
// schema resolution, so today this is defensive: it keeps the walk
// terminating if a resolved schema is ever constructed without going through
// Resolve.
func (v *Validator) isActionDescendant(actionUID, ancestorUID types.EntityUID) bool {
	visited := map[types.EntityUID]struct{}{actionUID: {}}
	stack := []types.EntityUID{actionUID}
	for len(stack) > 0 {
		current := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for parent := range v.schema.Actions[current].Entity.Parents.All() {
			if parent == ancestorUID {
				return true
			}
			if _, seen := visited[parent]; !seen {
				visited[parent] = struct{}{}
				stack = append(stack, parent)
			}
		}
	}
	return false
}

func (v *Validator) getEntityTypesIn(target types.EntityType) []types.EntityType {
	result := []types.EntityType{target}
	for name, entity := range v.schema.Entities {
		if slices.Contains(entity.ParentTypes, target) {
			result = append(result, name)
		}
	}
	changed := true
	for changed {
		changed = false
		for name, entity := range v.schema.Entities {
			if slices.Contains(result, name) {
				continue
			}
			for _, parent := range entity.ParentTypes {
				if slices.Contains(result, parent) {
					result = append(result, name)
					changed = true
					break
				}
			}
		}
	}
	return result
}

func (v *Validator) typecheckConditions(envs []requestEnv, conditions []ast.ConditionType) error {
	var allErrs []error
	for _, cond := range conditions {
		// Collect error multisets per environment and merge (element-wise max count).
		// For dynamic tag-key diagnostics:
		// - `principal.*` tag keys aggregate by principal type
		// - `resource.*` tag keys aggregate by resource type
		type errEntry struct {
			err   error
			count int
		}
		merged := map[string]*errEntry{}
		var mergedOrder []string
		principalTagByType := map[string]map[types.EntityType]int{}
		resourceTagByType := map[string]map[types.EntityType]int{}
		for _, env := range envs {
			caps := newCapabilitySet()
			t, _, err := v.typeOfExpr(&env, cond.Body, caps)
			var envErrors []error
			if err != nil {
				envErrors = flattenErrors(err)
			}
			if t != nil && !isBoolType(t) {
				envErrors = append(envErrors, fmt.Errorf("unexpected type: expected Bool but saw %s", cedarTypeName(t)))
			}
			// Count occurrences of each error message in this environment
			type envErr struct {
				err   error
				count int
			}
			envCounts := map[string]*envErr{}
			for _, e := range envErrors {
				msg := e.Error()
				if ee, ok := envCounts[msg]; ok {
					ee.count++
				} else {
					envCounts[msg] = &envErr{err: e, count: 1}
				}
			}
			for msg, ee := range envCounts {
				if _, ok := merged[msg]; !ok {
					mergedOrder = append(mergedOrder, msg)
					merged[msg] = &errEntry{err: ee.err, count: ee.count}
				}
				merged[msg].count = max(merged[msg].count, ee.count)
				var ute *unsafeTagAccessError
				if errors.As(ee.err, &ute) {
					if ute.usesPrincipal {
						byType, ok := principalTagByType[msg]
						if !ok {
							byType = map[types.EntityType]int{}
							principalTagByType[msg] = byType
						}
						if ee.count > byType[env.principalType] {
							byType[env.principalType] = ee.count
						}
					}
					if ute.usesResource {
						byType, ok := resourceTagByType[msg]
						if !ok {
							byType = map[types.EntityType]int{}
							resourceTagByType[msg] = byType
						}
						if ee.count > byType[env.resourceType] {
							byType[env.resourceType] = ee.count
						}
					}
				}
			}
		}
		for _, msg := range mergedOrder {
			if byType, ok := principalTagByType[msg]; ok {
				total := 0
				for _, count := range byType {
					total += count
				}
				if total > 0 {
					merged[msg].count = total
				}
				continue
			}
			if byType, ok := resourceTagByType[msg]; ok {
				total := 0
				for _, count := range byType {
					total += count
				}
				if total > 0 {
					merged[msg].count = total
				}
			}
		}
		// Emit merged errors preserving first-seen order and original error types
		for _, msg := range mergedOrder {
			me := merged[msg]
			for range me.count {
				allErrs = append(allErrs, me.err)
			}
		}
	}
	return errors.Join(allErrs...)
}

// validateEnumEntities checks the ID of every enum entity literal in the policy,
// returning an error for each occurrence of an undeclared one. Like Rust, this
// is separate from scope validation and typechecking, so that an undeclared ID
// affects neither the entity types a scope constrains to nor the types of
// expressions, and is reported even if the conditions aren't typechecked.
func (v *Validator) validateEnumEntities(policy *ast.Policy) []error {
	var errs []error
	check := func(uid types.EntityUID) {
		if enum, ok := v.schema.Enums[uid.Type]; ok {
			if err := enum.Validate(uid); err != nil {
				errs = append(errs, err)
			}
		}
	}

	for _, scope := range []ast.IsScopeNode{policy.Principal, policy.Resource} {
		switch sc := scope.(type) {
		case ast.ScopeTypeEq:
			check(sc.Entity)
		case ast.ScopeTypeIn:
			check(sc.Entity)
		case ast.ScopeTypeIsIn:
			check(sc.Entity)
		case ast.ScopeTypeAll, ast.ScopeTypeInSet, ast.ScopeTypeIs:
			continue
		}
	}

	for _, cond := range policy.Conditions {
		ast.Inspect(ast.NewNode(cond.Body), func(n ast.IsNode) bool {
			if val, ok := n.(ast.NodeValue); ok {
				if uid, ok := val.Value.(types.EntityUID); ok {
					check(uid)
				}
			}
			return true
		})
	}
	return errs
}
