package application_context

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"unicode/utf8"
)

func validateCollectionConfig(env AppGrantEnv, v AppGrantValidation, raw json.RawMessage, path string, errs *AppGrantErrors) (*AppCollectionConfig, bool) {
	obj, ok := decodeExactObject(raw, AppGrantKeyTable["collection"], path, errs)
	if !ok && obj == nil {
		return nil, false
	}
	c := &AppCollectionConfig{ListScope: AppScopeOwn, EditScope: AppScopeOwn}
	newGroup := false

	// groupId: a group id, or "new" when the caller creates one.
	if gRaw, present := obj["groupId"]; !present {
		errs.add(path+".groupId", "is required")
	} else {
		var asString string
		if json.Unmarshal(gRaw, &asString) == nil {
			if asString == "new" && v.AllowNewGroup {
				newGroup = true
			} else if asString == "new" {
				errs.add(path+".groupId", "\"new\" is only accepted when an app is created; name an existing group")
			} else {
				errs.add(path+".groupId", "must be the id of a group")
			}
		} else if f, isInt, good := numberValue(gRaw); !good || !isInt || f < 1 {
			errs.add(path+".groupId", "must be the id of a group")
		} else {
			id := uint(f)
			c.GroupID = id
			checkGroupForWrite(env, id, path+".groupId", errs)
		}
	}

	if f, isInt, present := numberKey(obj, "noteTypeId", path, errs); present {
		if !isInt || f < 1 {
			errs.add(path+".noteTypeId", "must be the id of a note type")
		} else if exists, err := env.NoteTypeExists(uint(f)); err != nil {
			errs.add(path+".noteTypeId", "could not be checked: %v", err)
		} else if !exists {
			errs.add(path+".noteTypeId", "note type %d does not exist", uint(f))
		} else {
			c.NoteTypeID = uint(f)
		}
	}

	if tags, present, good := uintListKey(obj, "tags", path, errs); present && good {
		c.Tags = sortedUnique(tags)
		if missing, err := env.MissingTags(c.Tags); err != nil {
			errs.add(path+".tags", "could not be checked: %v", err)
		} else if len(missing) > 0 {
			errs.add(path+".tags", "tag %d does not exist", missing[0])
		}
	}

	// Fields first: titleField is checked against them.
	validateCollectionFields(obj, c, path, errs)

	if title, present := stringKey(obj, "titleField", path, errs); !present {
		errs.add(path+".titleField", "is required")
	} else {
		c.TitleField = title
		f := c.Field(title)
		if f == nil {
			errs.add(path+".titleField", "%q is not a declared field", title)
		} else {
			if f.Type != AppFieldString {
				errs.add(path+".titleField", "%q must be a string field (it becomes the note's name)", title)
			}
			if !f.Required {
				errs.add(path+".titleField", "%q must be required, so every entry has a name", title)
			}
			if f.Private {
				errs.add(path+".titleField", "%q is private; the title becomes the note's name, which queries can project", title)
			}
		}
	}

	if perms, present, good := stringListKey(obj, "permissions", path, errs); !present {
		errs.add(path+".permissions", "is required")
	} else if good {
		have := map[string]bool{}
		for i, p := range perms {
			if !containsString(appPermissionOrder, p) {
				errs.add(fmt.Sprintf("%s.permissions[%d]", path, i), "must be list, create, update or delete")
				continue
			}
			have[p] = true
		}
		if len(perms) == 0 {
			errs.add(path+".permissions", "needs at least one of list, create, update, delete")
		}
		for _, p := range appPermissionOrder {
			if have[p] {
				c.Permissions = append(c.Permissions, p)
			}
		}
	}

	for _, key := range []string{"listScope", "editScope"} {
		if s, present := stringKey(obj, key, path, errs); present {
			if s != AppScopeOwn && s != AppScopeAll {
				errs.add(path+"."+key, "must be own or all")
				continue
			}
			if key == "listScope" {
				c.ListScope = s
			} else {
				c.EditScope = s
			}
		}
	}

	if n, present, good := intKey(obj, "maxEntries", path, errs); !present {
		errs.add(path+".maxEntries", "is required")
	} else if good {
		if n < 1 || n > AppMaxEntriesCeiling {
			errs.add(path+".maxEntries", "must be 1 to %d", AppMaxEntriesCeiling)
		}
		c.MaxEntries = n
	}
	return c, newGroup
}

func checkGroupForWrite(env AppGrantEnv, id uint, path string, errs *AppGrantErrors) {
	exists, err := env.GroupExists(id)
	if err != nil {
		errs.add(path, "could not be checked: %v", err)
		return
	}
	if !exists {
		errs.add(path, "group %d does not exist", id)
		return
	}
	can, err := env.CanWriteGroup(id)
	if err != nil {
		errs.add(path, "could not be checked: %v", err)
		return
	}
	if !can {
		errs.forbid(path, "you cannot write to group %d", id)
	}
}

func validateCollectionFields(obj map[string]json.RawMessage, c *AppCollectionConfig, path string, errs *AppGrantErrors) {
	raw, present := obj["fields"]
	if !present {
		errs.add(path+".fields", "is required")
		return
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		errs.add(path+".fields", "must be an array of fields")
		return
	}
	if len(items) == 0 {
		errs.add(path+".fields", "needs at least one field")
		return
	}
	if len(items) > AppMaxFields {
		errs.add(path+".fields", "at most %d fields are allowed; got %d", AppMaxFields, len(items))
		return
	}
	seen := map[string]bool{}
	for i, item := range items {
		fpath := fmt.Sprintf("%s.fields[%d]", path, i)
		f, ok := validateField(item, fpath, errs)
		if !ok {
			continue
		}
		if seen[f.Name] {
			errs.add(fpath+".name", "%q is declared twice", f.Name)
			continue
		}
		seen[f.Name] = true
		c.Fields = append(c.Fields, f)
	}
}

func validateField(raw json.RawMessage, path string, errs *AppGrantErrors) (AppField, bool) {
	var f AppField
	before := len(*errs)
	obj, ok := decodeExactObject(raw, AppGrantKeyTable["field"], path, errs)
	if !ok && obj == nil {
		return f, false
	}

	if name, present := stringKey(obj, "name", path, errs); !present {
		errs.add(path+".name", "is required")
	} else if !appFieldNameRE.MatchString(name) {
		errs.add(path+".name", "must match [a-zA-Z][a-zA-Z0-9_]{0,39}")
	} else {
		f.Name = name
	}

	typ, present := stringKey(obj, "type", path, errs)
	switch {
	case !present:
		errs.add(path+".type", "is required")
	case !containsString([]string{AppFieldString, AppFieldText, AppFieldNumber, AppFieldBoolean, AppFieldEnum, AppFieldDate}, typ):
		errs.add(path+".type", "must be one of string, text, number, boolean, enum, date")
	default:
		f.Type = typ
	}

	f.Required, _ = boolKey(obj, "required", path, errs)
	f.Private, _ = boolKey(obj, "private", path, errs)
	f.Searchable, _ = boolKey(obj, "searchable", path, errs)
	if f.Searchable && f.Private {
		errs.add(path+".searchable", "a private field cannot be searchable: search would index data visitors can never read")
	}

	// maxLength: string and text only.
	if n, present, good := intKey(obj, "maxLength", path, errs); present {
		switch f.Type {
		case AppFieldString, AppFieldText:
			limit := AppMaxStringLen
			if f.Type == AppFieldText {
				limit = AppMaxTextLen
			}
			if good && (n < 1 || n > limit) {
				if n < 1 {
					errs.add(path+".maxLength", "must be at least 1")
				} else {
					errs.add(path+".maxLength", "must be at most %d for a %s field", limit, f.Type)
				}
			} else if good {
				f.MaxLength = &n
			}
		default:
			errs.add(path+".maxLength", "applies to string and text fields only")
		}
	}
	switch f.Type {
	case AppFieldString:
		if f.MaxLength == nil {
			n := AppDefaultStringLen
			f.MaxLength = &n
		}
	case AppFieldText:
		if f.MaxLength == nil {
			n := AppDefaultTextLen
			f.MaxLength = &n
		}
	}

	// min, max, integer: number only.
	for _, key := range []string{"min", "max"} {
		val, _, present := numberKey(obj, key, path, errs)
		if !present {
			continue
		}
		if f.Type != AppFieldNumber {
			errs.add(path+"."+key, "applies to number fields only")
			continue
		}
		val = val + 0 // normalize -0
		if key == "min" {
			f.Min = &val
		} else {
			f.Max = &val
		}
	}
	if f.Min != nil && f.Max != nil && *f.Min > *f.Max {
		errs.add(path+".min", "%v is above max %v", *f.Min, *f.Max)
	}
	if integer, present := boolKey(obj, "integer", path, errs); present {
		if f.Type != AppFieldNumber {
			errs.add(path+".integer", "applies to number fields only")
		} else {
			f.Integer = integer
		}
	}

	// format: email on a string.
	if format, present := stringKey(obj, "format", path, errs); present {
		switch {
		case f.Type != AppFieldString:
			errs.add(path+".format", "applies to string fields only")
		case format != "email":
			errs.add(path+".format", "only \"email\" is supported")
		default:
			f.Format = format
		}
	}

	// options: enum only, 1 to 50 distinct non-empty strings.
	options, optPresent, optGood := stringListKey(obj, "options", path, errs)
	switch {
	case f.Type == AppFieldEnum:
		if !optPresent || (optGood && (len(options) < 1 || len(options) > AppMaxEnumOptions)) {
			errs.add(path+".options", "an enum needs 1 to %d options", AppMaxEnumOptions)
		} else if optGood {
			seen := map[string]bool{}
			for i, o := range options {
				opath := fmt.Sprintf("%s.options[%d]", path, i)
				switch {
				case o == "":
					errs.add(opath, "must not be empty")
				case utf8.RuneCountInString(o) > AppMaxEnumOptionLen:
					errs.add(opath, "must be at most %d characters", AppMaxEnumOptionLen)
				case seen[o]:
					errs.add(opath, "%q is listed twice", o)
				}
				checkShownText(o, opath, false, errs)
				seen[o] = true
			}
			f.Options = options
		}
	case optPresent:
		errs.add(path+".options", "applies to enum fields only")
	}
	return f, len(*errs) == before
}

// float is used by summaries and tests to print numbers without a trailing .0.
func formatAppNumber(f float64) string {
	if f == math.Trunc(f) && math.Abs(f) < 1e15 {
		return fmt.Sprintf("%d", int64(f))
	}
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%f", f), "0"), ".")
}
