package application_context

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
	"unicode/utf8"

	"mahresources/mrql"
)

var appTextParamRE = regexp.MustCompile(`(?i)\bTEXT\s*~\s*\$`)

// appQueryAllowedFields is the projection allow-list of a query grant.
var appQueryAllowedFields = []string{"id", "name", "description", "created", "updated", "tags"}

// appQueryResourceFields are projectable on resource queries only.
var appQueryResourceFields = []string{"contentType", "fileSize", "width", "height"}

func validateQueryConfig(env AppGrantEnv, raw json.RawMessage, path string, errs *AppGrantErrors) *AppQueryConfig {
	obj, ok := decodeExactObject(raw, AppGrantKeyTable["query"], path, errs)
	if !ok && obj == nil {
		return nil
	}
	q := &AppQueryConfig{Params: []AppQueryParam{}}

	// params first: the query is checked against them.
	validateQueryParams(obj, q, path, errs)

	var entity mrql.EntityType
	if src, present := stringKey(obj, "mrql", path, errs); !present {
		errs.add(path+".mrql", "is required")
	} else if strings.TrimSpace(src) == "" {
		errs.add(path+".mrql", "is required: the query must not be blank")
	} else if len(src) > AppMaxQueryMRQLBytes {
		errs.add(path+".mrql", "is %d bytes; at most %d are allowed", len(src), AppMaxQueryMRQLBytes)
	} else {
		checkShownText(src, path+".mrql", true, errs)
		q.MRQL = src
		entity = checkQueryText(src, q.Params, path+".mrql", errs)
	}

	// fields: the allow-list.
	if fields, present, good := stringListKey(obj, "fields", path, errs); !present {
		errs.add(path+".fields", "is required")
	} else if good {
		if len(fields) == 0 {
			errs.add(path+".fields", "needs at least one field")
		}
		if len(fields) > AppMaxQueryFields {
			errs.add(path+".fields", "at most %d fields are allowed", AppMaxQueryFields)
		}
		seen := map[string]bool{}
		for i, f := range fields {
			fpath := fmt.Sprintf("%s.fields[%d]", path, i)
			if seen[f] {
				errs.add(fpath, "%q is listed twice", f)
				continue
			}
			seen[f] = true
			checkQueryField(f, entity, fpath, errs)
		}
		q.Fields = fields
	}
	if q.MRQL != "" && q.Fields != nil {
		checkParamVisibility(q, path+".mrql", errs)
	}

	if n, present, good := intKey(obj, "limit", path, errs); !present {
		errs.add(path+".limit", "is required")
	} else if good {
		if n < 1 || n > AppMaxQueryLimit {
			errs.add(path+".limit", "must be 1 to %d", AppMaxQueryLimit)
		}
		q.Limit = n
	}
	q.Total, _ = boolKey(obj, "total", path, errs)

	validateQueryScope(env, obj, q, path, errs)
	return q
}

func validateQueryScope(env AppGrantEnv, obj map[string]json.RawMessage, q *AppQueryConfig, path string, errs *AppGrantErrors) {
	scope, hasScope := stringKey(obj, "scope", path, errs)
	f, isInt, hasGroup := numberKey(obj, "scopeGroupId", path, errs)
	switch {
	case hasScope && hasGroup:
		errs.add(path+".scope", "give scopeGroupId or scope \"everything\", not both")
		return
	case hasScope:
		if scope != AppScopeEverything {
			errs.add(path+".scope", "the only accepted value is \"everything\"; otherwise give scopeGroupId")
			return
		}
		if !env.Unconfined() {
			errs.forbid(path+".scope", "scope \"everything\" needs an unconfined account; this account is limited to a group's subtree")
			return
		}
		q.Scope = AppScopeEverything
	case hasGroup:
		if !isInt || f < 1 {
			errs.add(path+".scopeGroupId", "must be the id of a group")
			return
		}
		id := uint(f)
		exists, err := env.GroupExists(id)
		switch {
		case err != nil:
			errs.add(path+".scopeGroupId", "could not be checked: %v", err)
			return
		case !exists:
			errs.add(path+".scopeGroupId", "group %d does not exist", id)
			return
		}
		if can, err := env.CanSeeGroup(id); err != nil {
			errs.add(path+".scopeGroupId", "could not be checked: %v", err)
			return
		} else if !can {
			errs.forbid(path+".scopeGroupId", "you cannot see group %d", id)
			return
		}
		q.ScopeGroupID = id
	default:
		errs.add(path+".scopeGroupId", "is required unless scope is \"everything\"")
	}
}

// checkQueryText parses, rule-checks and dry-binds the grant's MRQL and returns
// the entity type it targets (unspecified when it could not be determined).
func checkQueryText(src string, params []AppQueryParam, path string, errs *AppGrantErrors) mrql.EntityType {
	parsed, err := mrql.Parse(src)
	if err != nil {
		if appTextParamRE.MatchString(src) {
			errs.add(path, "TEXT ~ $param is not allowed: a full-text match searches name and description whether or not they are listed, so a visitor could probe unlisted text. Use TEXT ~ \"fixed words\" with a constant")
		} else {
			errs.add(path, "does not parse: %s", queryErrText(err))
		}
		return mrql.EntityUnspecified
	}
	before := len(*errs)

	if parsed.Scope != nil {
		errs.add(path, "a SCOPE clause is not allowed in a grant's query; use scopeGroupId instead")
	}
	if containsScopeCondition(parsed.Where) {
		errs.add(path, "a scope condition is not allowed in a grant's query; use scopeGroupId instead")
	}
	// A summary (aggregates with no GROUP BY key, parsed.IsSummary) also carries a
	// GroupBy clause, so this refuses grouped queries and summaries alike: a grant
	// returns entity rows, never aggregated ones.
	if parsed.IsSummary() {
		errs.add(path, "aggregates (COUNT(), SUM() and the like) are not supported in a grant's query: a grant returns rows, not a summary")
	} else if parsed.GroupBy != nil {
		errs.add(path, "GROUP BY is not supported in a grant's query")
	}
	for _, ob := range parsed.OrderBy {
		if ob.Random {
			errs.add(path, "ORDER BY RANDOM() is not allowed: paging over a random order skips and repeats rows")
		}
	}
	if parsed.Limit >= 0 || parsed.Offset >= 0 {
		errs.add(path, "LIMIT and OFFSET are not allowed in a grant's query: paging belongs to the grant's limit and the visitor's page")
	}
	if paramRegexOperator(parsed.Where) {
		errs.add(path, "~* and !~* cannot be compared against a $param: a visitor-supplied regular expression can run for a long time and match more than a visitor is shown")
	}
	for _, name := range linkedRowFields(parsed) {
		errs.add(path, "%s is not allowed in a grant's query: it tests linked rows the grant does not return, so the result would tell a visitor about them", name)
	}
	if containsSimilarTo(parsed.Where) {
		errs.add(path, "SIMILAR TO is not allowed in a grant's query: it is heavy and needs resource ids from visitors")
	}

	// Every $name must be declared and every declared param used.
	used := mrql.ListParams(parsed)
	declared := map[string]bool{}
	for _, p := range params {
		declared[p.Name] = true
	}
	for _, name := range used {
		if !declared[name] {
			errs.add(path, "parameter $%s is not declared in params", name)
		}
	}
	// (An unused declared param is reported on the param itself.)

	if len(*errs) > before {
		return mrql.ExtractEntityType(parsed)
	}

	// Dry bind with each param's default, then validate.
	vals := map[string]any{}
	usedNow := map[string]bool{}
	for _, name := range used {
		usedNow[name] = true
	}
	for _, p := range params {
		if !usedNow[p.Name] {
			continue // reported on the param itself
		}
		switch d := p.Default.(type) {
		case float64:
			vals[p.Name] = d
		case string:
			vals[p.Name] = AppForceStringParam(d)
		}
	}
	bound, perr := mrql.Parse(src)
	if perr == nil {
		if err := mrql.BindParams(bound, vals); err != nil {
			errs.add(path, "parameters do not bind: %s", queryErrText(err))
			return mrql.ExtractEntityType(parsed)
		}
		if err := mrql.Validate(bound); err != nil {
			errs.add(path, "does not validate: %s", queryErrText(err))
			return mrql.ExtractEntityType(parsed)
		}
	}
	entity := mrql.ExtractEntityType(parsed)
	if entity == mrql.EntityUnspecified {
		errs.add(path, "must target one entity: add type = \"resource\", \"note\" or \"group\" at the top level (AND-ed, not under OR or NOT); cross-entity queries are not allowed")
	}
	return entity
}

func queryErrText(err error) string {
	var pe *mrql.ParseError
	var ve *mrql.ValidationError
	switch {
	case errors.As(err, &pe):
		return fmt.Sprintf("%s (position %d)", pe.Message, pe.Pos)
	case errors.As(err, &ve):
		return fmt.Sprintf("%s (position %d)", ve.Message, ve.Pos)
	}
	return err.Error()
}

// containsSimilarTo reports a SIMILAR TO predicate anywhere in the filter.
func containsSimilarTo(n mrql.Node) bool {
	switch x := n.(type) {
	case *mrql.SimilarToExpr:
		return true
	case *mrql.BinaryExpr:
		return containsSimilarTo(x.Left) || containsSimilarTo(x.Right)
	case *mrql.NotExpr:
		return containsSimilarTo(x.Expr)
	}
	return false
}

// linkedRowFields returns the fields in the filter and in ORDER BY that read
// rows other than the returned ones through a link, each once.
func linkedRowFields(q *mrql.Query) []string {
	seen := map[string]bool{}
	var names []string
	add := func(f *mrql.FieldExpr) {
		if mrql.ReadsLinkedRows(f) && !seen[f.Name()] {
			seen[f.Name()] = true
			names = append(names, f.Name())
		}
	}
	var walk func(n mrql.Node)
	walk = func(n mrql.Node) {
		switch x := n.(type) {
		case *mrql.BinaryExpr:
			walk(x.Left)
			walk(x.Right)
		case *mrql.NotExpr:
			walk(x.Expr)
		case *mrql.ComparisonExpr:
			add(x.Field)
		case *mrql.InExpr:
			add(x.Field)
		case *mrql.IsExpr:
			add(x.Field)
		}
	}
	walk(q.Where)
	for _, ob := range q.OrderBy {
		add(ob.Field)
	}
	return names
}

// containsScopeCondition reports a scope condition anywhere in the filter.
func containsScopeCondition(n mrql.Node) bool {
	switch x := n.(type) {
	case *mrql.ScopeCondition:
		return true
	case *mrql.BinaryExpr:
		return containsScopeCondition(x.Left) || containsScopeCondition(x.Right)
	case *mrql.NotExpr:
		return containsScopeCondition(x.Expr)
	}
	return false
}

// paramRegexOperator reports a regular-expression comparison (~*, !~*) whose
// value is a $param, anywhere in the filter.
func paramRegexOperator(n mrql.Node) bool {
	switch x := n.(type) {
	case *mrql.BinaryExpr:
		return paramRegexOperator(x.Left) || paramRegexOperator(x.Right)
	case *mrql.NotExpr:
		return paramRegexOperator(x.Expr)
	case *mrql.ComparisonExpr:
		_, isParam := x.Value.(*mrql.ParamRef)
		return isParam && (x.Operator.Type == mrql.TokenRegex || x.Operator.Type == mrql.TokenNotRegex)
	}
	return false
}

// paramComparedFields returns the field names a $param is compared against, in
// the filter: "name ~ $q" and "created BETWEEN $a AND $b" both count.
func paramComparedFields(n mrql.Node, out map[string]string) {
	switch x := n.(type) {
	case *mrql.BinaryExpr:
		paramComparedFields(x.Left, out)
		paramComparedFields(x.Right, out)
	case *mrql.NotExpr:
		paramComparedFields(x.Expr, out)
	case *mrql.ComparisonExpr:
		if pr, ok := x.Value.(*mrql.ParamRef); ok {
			out[x.Field.Name()] = pr.Name
		}
	case *mrql.InExpr:
		for _, v := range x.Values {
			if pr, ok := v.(*mrql.ParamRef); ok {
				out[x.Field.Name()] = pr.Name
			}
		}
	}
}

// checkParamVisibility enforces that every field a visitor-supplied $param is
// compared against is also projected, so a visitor can only probe values they
// are shown anyway. The match is on the exact field path: meta.a.b is not
// covered by a projected meta.a.
func checkParamVisibility(q *AppQueryConfig, path string, errs *AppGrantErrors) {
	parsed, err := mrql.Parse(q.MRQL)
	if err != nil {
		return
	}
	compared := map[string]string{}
	paramComparedFields(parsed.Where, compared)
	for field, param := range compared {
		if !containsString(q.Fields, field) {
			errs.add(path, "$%s is compared against %q, which must also be listed in fields: a visitor could otherwise probe values they are never shown", param, field)
		}
	}
}

func checkQueryField(f string, entity mrql.EntityType, path string, errs *AppGrantErrors) {
	switch {
	case containsString(appQueryAllowedFields, f):
	case strings.HasPrefix(f, "meta.") && appMetaKeyRE.MatchString(strings.TrimPrefix(f, "meta.")):
	case containsString(appQueryResourceFields, f):
		if entity != mrql.EntityResource && entity != mrql.EntityUnspecified {
			errs.add(path, "%q is a resource field and this query targets %s", f, entity)
		}
	default:
		errs.add(path, "%q is not an allowed field (allowed: id, name, description, created, updated, tags, meta.<key>, and for resources contentType, fileSize, width, height)", f)
	}
}

func validateQueryParams(obj map[string]json.RawMessage, q *AppQueryConfig, path string, errs *AppGrantErrors) {
	raw, present := obj["params"]
	if !present {
		return
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		errs.add(path+".params", "must be an array of params")
		return
	}
	if len(items) > AppMaxQueryParams {
		errs.add(path+".params", "at most %d params are allowed", AppMaxQueryParams)
		return
	}
	seen := map[string]bool{}
	for i, item := range items {
		ppath := fmt.Sprintf("%s.params[%d]", path, i)
		p, ok := validateQueryParam(item, ppath, errs)
		if !ok {
			continue
		}
		if seen[p.Name] {
			errs.add(ppath+".name", "%q is declared twice", p.Name)
			continue
		}
		seen[p.Name] = true
		q.Params = append(q.Params, p)
	}
	// An unused param is reported after the query is read, in the caller; here
	// the names are only recorded. (checkUnusedParams runs from the caller.)
	if src, ok := stringKey(obj, "mrql", path, &AppGrantErrors{}); ok {
		if parsed, err := mrql.Parse(src); err == nil {
			usedNames := map[string]bool{}
			for _, n := range mrql.ListParams(parsed) {
				usedNames[n] = true
			}
			for i, p := range q.Params {
				if !usedNames[p.Name] {
					errs.add(fmt.Sprintf("%s.params[%d].name", path, i), "%q is declared but never used in the mrql", p.Name)
				}
			}
		}
	}
}

func validateQueryParam(raw json.RawMessage, path string, errs *AppGrantErrors) (AppQueryParam, bool) {
	var p AppQueryParam
	before := len(*errs)
	obj, ok := decodeExactObject(raw, AppGrantKeyTable["param"], path, errs)
	if !ok && obj == nil {
		return p, false
	}
	if name, present := stringKey(obj, "name", path, errs); !present {
		errs.add(path+".name", "is required")
	} else if !appParamNameRE.MatchString(name) {
		errs.add(path+".name", "must match [A-Za-z][A-Za-z0-9_]{0,39}")
	} else {
		p.Name = name
	}
	typ, present := stringKey(obj, "type", path, errs)
	switch {
	case !present:
		errs.add(path+".type", "is required")
	case typ != AppFieldString && typ != AppFieldNumber && typ != AppFieldEnum:
		errs.add(path+".type", "must be string, number or enum")
	default:
		p.Type = typ
	}

	if n, present, good := intKey(obj, "maxLength", path, errs); present {
		switch {
		case p.Type != AppFieldString:
			errs.add(path+".maxLength", "applies to string params only")
		case good && (n < 1 || n > AppMaxStringLen):
			errs.add(path+".maxLength", "must be 1 to %d", AppMaxStringLen)
		case good:
			p.MaxLength = &n
		}
	}
	if p.Type == AppFieldString && p.MaxLength == nil {
		n := AppDefaultStringLen
		p.MaxLength = &n
	}
	for _, key := range []string{"min", "max"} {
		val, _, present := numberKey(obj, key, path, errs)
		if !present {
			continue
		}
		if p.Type != AppFieldNumber {
			errs.add(path+"."+key, "applies to number params only")
			continue
		}
		val = val + 0
		if key == "min" {
			p.Min = &val
		} else {
			p.Max = &val
		}
	}
	if p.Min != nil && p.Max != nil && *p.Min > *p.Max {
		errs.add(path+".min", "%v is above max %v", *p.Min, *p.Max)
	}

	options, optPresent, optGood := stringListKey(obj, "options", path, errs)
	switch {
	case p.Type == AppFieldEnum:
		if !optPresent || (optGood && (len(options) < 1 || len(options) > AppMaxEnumOptions)) {
			errs.add(path+".options", "an enum needs 1 to %d options", AppMaxEnumOptions)
		} else if optGood {
			dup := map[string]bool{}
			for i, o := range options {
				opath := fmt.Sprintf("%s.options[%d]", path, i)
				switch {
				case o == "":
					errs.add(opath, "must not be empty")
				case utf8.RuneCountInString(o) > AppMaxEnumOptionLen:
					errs.add(opath, "must be at most %d characters", AppMaxEnumOptionLen)
				case dup[o]:
					errs.add(opath, "%q is listed twice", o)
				}
				checkShownText(o, opath, false, errs)
				dup[o] = true
			}
			p.Options = options
		}
	case optPresent:
		errs.add(path+".options", "applies to enum params only")
	}

	// default: typed, within the param's own limits.
	defRaw, hasDefault := obj["default"]
	switch p.Type {
	case AppFieldString, AppFieldEnum:
		def := ""
		if p.Type == AppFieldEnum && len(p.Options) > 0 {
			def = p.Options[0]
		}
		if hasDefault {
			if err := json.Unmarshal(defRaw, &def); err != nil {
				errs.add(path+".default", "must be a string")
				def = ""
			}
		}
		checkShownText(def, path+".default", false, errs)
		switch {
		case p.Type == AppFieldString && p.MaxLength != nil && utf8.RuneCountInString(def) > *p.MaxLength:
			errs.add(path+".default", "is longer than maxLength %d", *p.MaxLength)
		case p.Type == AppFieldEnum && hasDefault && !containsString(p.Options, def):
			errs.add(path+".default", "must be one of the options")
		}
		p.Default = def
	case AppFieldNumber:
		def := 0.0
		if p.Min != nil && def < *p.Min {
			def = *p.Min
		}
		if p.Max != nil && def > *p.Max {
			def = *p.Max
		}
		if hasDefault {
			f, _, good := numberValue(defRaw)
			if !good {
				errs.add(path+".default", "must be a number")
			} else {
				def = f
				if (p.Min != nil && def < *p.Min) || (p.Max != nil && def > *p.Max) {
					errs.add(path+".default", "is outside min and max")
				}
			}
		}
		if math.IsNaN(def) {
			def = 0
		}
		p.Default = def
	}
	return p, len(*errs) == before
}

// checkQueriesAgainstPrivateFields rejects a query grant that projects, filters
// on or sorts by a meta.<key> which is a private field of a collection grant it
// could reach:
// one in the same save, one in another block of the note, or one whose group
// lies inside the query's scope. The match is by field name and does not
// evaluate the query, so it is conservative.
func checkQueriesAgainstPrivateFields(env AppGrantEnv, v AppGrantValidation, grants []AppGrant, errs *AppGrantErrors) {
	var inSave []AppPrivateField
	for _, g := range grants {
		if g.Collection == nil {
			continue
		}
		for _, name := range g.Collection.PrivateFieldNames() {
			inSave = append(inSave, AppPrivateField{Grant: g.Label, Field: name})
		}
	}
	for i, g := range grants {
		if g.Query == nil {
			continue
		}
		hasMeta := false
		for _, f := range g.Query.Fields {
			if strings.HasPrefix(f, "meta.") {
				hasMeta = true
			}
		}
		orderKeys := appQueryOrderMetaKeys(g.Query)
		whereKeys := appQueryWhereMetaKeys(g.Query)
		if !hasMeta && len(orderKeys) == 0 && len(whereKeys) == 0 {
			continue
		}
		reachable := inSave
		elsewhere, err := env.PrivateFieldsElsewhere(v.NoteID, v.BlockID, g.Query.ScopeGroupID, g.Query.Scope == AppScopeEverything)
		if err != nil {
			errs.add(fmt.Sprintf("grants[%d].config", i), "private fields could not be checked: %v", err)
			continue
		}
		reachable = append(append([]AppPrivateField(nil), inSave...), elsewhere...)
		for j, f := range g.Query.Fields {
			key, ok := strings.CutPrefix(f, "meta.")
			if !ok {
				continue
			}
			for _, p := range reachable {
				if p.Field == key {
					errs.add(fmt.Sprintf("grants[%d].config.fields[%d]", i, j), "meta.%s is private in '%s'", key, p.Grant)
					break
				}
			}
		}
		for _, key := range whereKeys {
			for _, p := range reachable {
				if p.Field == key {
					errs.add(fmt.Sprintf("grants[%d].config.mrql", i), "a filter on meta.%s would reveal which entries hold a private value: meta.%s is private in '%s'", key, key, p.Grant)
					break
				}
			}
		}
		for _, key := range orderKeys {
			for _, p := range reachable {
				if p.Field == key {
					errs.add(fmt.Sprintf("grants[%d].config.mrql", i), "ORDER BY meta.%s would reveal the order of a private value: meta.%s is private in '%s'", key, key, p.Grant)
					break
				}
			}
		}
	}
}
