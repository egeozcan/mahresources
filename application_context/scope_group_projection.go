package application_context

import (
	"reflect"
	"sync"

	"mahresources/models"

	"gorm.io/gorm"
)

// A group-limited principal cannot read its scope root's parent, but the
// scope root's own row carries the foreign key. scopeGroupProjectionCallback is
// the one place that closes that: after a scoped query (and its preloads) ran,
// every Group the statement's destination can reach whose owner lies outside
// the principal's allow-list is presented as ownerless. Because the subtree is
// closed downward, the only such row is the scope root (or, for a stale
// snapshot, a group an admin has since moved out).
//
// It is a projection of what was read, not of what is stored. Anything that
// loads a group through a scoped handle and writes OwnerId back would write the
// masked nil over the real owner; UpdateGroup therefore reads the stored owner
// with a raw Scan (which skips this callback) and DuplicateGroup copies it the
// same way. Unscoped handles carry no scopeFilter and are untouched.

var (
	groupModelType  = reflect.TypeOf(models.Group{})
	reachesGroupMap sync.Map // reflect.Type -> bool
)

// typeReachesGroup reports whether a value of type t can hold a models.Group,
// directly or through pointers, slices, arrays and struct fields. It lets the
// walk skip time.Time, byte slices, strings and every entity that cannot lead
// to a group without visiting them.
func typeReachesGroup(t reflect.Type) bool {
	if v, ok := reachesGroupMap.Load(t); ok {
		return v.(bool)
	}
	res := reachesGroup(t, map[reflect.Type]bool{})
	reachesGroupMap.Store(t, res)
	return res
}

func reachesGroup(t reflect.Type, visiting map[reflect.Type]bool) bool {
	if t == groupModelType {
		return true
	}
	switch t.Kind() {
	case reflect.Ptr, reflect.Slice, reflect.Array:
		return reachesGroup(t.Elem(), visiting)
	case reflect.Struct:
		if visiting[t] {
			return false
		}
		visiting[t] = true
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if f.PkgPath != "" { // unexported
				continue
			}
			if reachesGroup(f.Type, visiting) {
				return true
			}
		}
	}
	return false
}

// scopeGroupProjectionCallback runs after gorm:preload on every query of a
// scoped handle.
func scopeGroupProjectionCallback(db *gorm.DB) {
	if db.Error != nil || db.Statement == nil || db.Statement.Dest == nil {
		return
	}
	sf := scopeFromContext(db.Statement.Context)
	if sf == nil {
		return
	}
	dest := reflect.ValueOf(db.Statement.Dest)
	if !typeReachesGroup(dest.Type()) {
		return
	}
	hideOutOfScopeGroupOwners(dest, sf, map[uintptr]struct{}{})
}

func hideOutOfScopeGroupOwners(v reflect.Value, sf *scopeFilter, visited map[uintptr]struct{}) {
	switch v.Kind() {
	case reflect.Ptr:
		if v.IsNil() || !typeReachesGroup(v.Type().Elem()) {
			return
		}
		p := v.Pointer()
		if _, seen := visited[p]; seen {
			return
		}
		visited[p] = struct{}{}
		hideOutOfScopeGroupOwners(v.Elem(), sf, visited)
	case reflect.Slice, reflect.Array:
		if !typeReachesGroup(v.Type().Elem()) {
			return
		}
		for i := 0; i < v.Len(); i++ {
			hideOutOfScopeGroupOwners(v.Index(i), sf, visited)
		}
	case reflect.Struct:
		if v.Type() == groupModelType && v.CanAddr() {
			g := v.Addr().Interface().(*models.Group)
			if g.OwnerId != nil && !sf.seesGroup(*g.OwnerId) {
				g.OwnerId, g.Owner = nil, nil
			}
		}
		if sf.reach != nil && v.CanAddr() {
			hideOwnerOutsideReach(v.Addr().Interface(), sf)
		}
		t := v.Type()
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if f.PkgPath != "" || !typeReachesGroup(f.Type) {
				continue
			}
			hideOutOfScopeGroupOwners(v.Field(i), sf, visited)
		}
	}
}

// hideOwnerOutsideReach does for a note and a resource what the walk does for a
// group. A group-limited principal sees neither without its owner, but a reach
// can hold a single one of them.
func hideOwnerOutsideReach(row any, sf *scopeFilter) {
	switch e := row.(type) {
	case *models.Note:
		if e.OwnerId != nil && !sf.seesGroup(*e.OwnerId) {
			e.OwnerId, e.Owner = nil, nil
		}
	case *models.Resource:
		if e.OwnerId != nil && !sf.seesGroup(*e.OwnerId) {
			e.OwnerId, e.Owner = nil, nil
		}
	}
}
