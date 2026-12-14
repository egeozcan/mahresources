package mrql

// ColumnInfo describes one column of an aggregated result for clients that draw
// it (the chart on /mrql, the CLI's JSON). It is parallel to
// AggregatedColumns and is derived from the query text alone, so it is the same
// on every dialect and costs nothing to compute.
type ColumnInfo struct {
	Name string `json:"name"`
	// Role is "key" for a GROUP BY key and "aggregate" for an aggregate.
	Role string `json:"role"`
	// Kind is category, date, bin, number, datetime or text.
	Kind string `json:"kind"`
	// Field is the source field the column is computed from ("" for COUNT()
	// and PERCENT()).
	Field string `json:"field,omitempty"`
	// Period is day, week, month or year on a date key.
	Period string `json:"period,omitempty"`
	// BinWidth and BinDecimals are set on every bin key; BinWidth is in the
	// field's base unit (bytes for fileSize).
	BinWidth    *float64 `json:"binWidth,omitempty"`
	BinDecimals *int     `json:"binDecimals,omitempty"`
	// Measure is count, percent, percent_if or value, on aggregates.
	Measure string `json:"measure,omitempty"`
	// Unit is "bytes" or "percent"; absent when the unit is not known.
	Unit string `json:"unit,omitempty"`
	// Label is the condition text behind a COUNT_IF / PERCENT_IF alias.
	Label string `json:"label,omitempty"`
	// Labels maps ID to name for a noteType or category key. The executor fills
	// it from the rows it returned; AggregatedColumnInfo never does.
	Labels map[string]string `json:"labels,omitempty"`
}

// AggregatedColumnInfo returns the ColumnInfo of every output column of an
// aggregated query, in AggregatedColumns order, or nil when q is not an
// aggregated query. Call after Validate.
func AggregatedColumnInfo(q *Query) []ColumnInfo {
	if q == nil || q.GroupBy == nil || len(q.GroupBy.Aggregates) == 0 {
		return nil
	}
	// The entity comes from the query's own `type = ...` when the caller has
	// not set Query.EntityType, as the translator does.
	entity := q.EntityType
	if entity == EntityUnspecified {
		entity = ExtractEntityType(q)
	}
	info := make([]ColumnInfo, 0, len(q.GroupBy.Fields)+len(q.GroupBy.Aggregates))
	for _, f := range q.GroupBy.Fields {
		info = append(info, keyColumnInfo(entity, f))
	}
	for _, agg := range q.GroupBy.Aggregates {
		info = append(info, aggregateColumnInfo(entity, agg))
	}
	return info
}

func keyColumnInfo(entity EntityType, f *FieldExpr) ColumnInfo {
	ci := ColumnInfo{Name: GroupKeyAlias(f), Role: "key", Field: f.Name()}
	switch {
	case f.Bin != nil:
		ci.Kind = "bin"
		width, decimals := f.Bin.Width, f.Bin.Decimals
		ci.BinWidth, ci.BinDecimals = &width, &decimals
		if f.Name() == "fileSize" {
			ci.Unit = "bytes"
		}
	case isDateBucketField(f, entity):
		ci.Kind = "date"
		ci.Field = f.Parts[0].Value
		ci.Period = f.Parts[1].Value
	case isCountPseudo(f):
		ci.Kind = "number"
	default:
		ci.Kind = fieldKind(entity, f)
		if ci.Kind == "number" && f.Name() == "fileSize" {
			ci.Unit = "bytes"
		}
		// A numeric foreign key names a thing, it is not a quantity.
		switch f.Name() {
		case "noteType", "category", "owner":
			ci.Kind = "category"
		}
	}
	return ci
}

// fieldKind is the column kind of the values a field holds.
func fieldKind(entity EntityType, f *FieldExpr) string {
	fd, ok := LookupField(entity, f.Name())
	if !ok {
		return "text"
	}
	switch fd.Type {
	case FieldNumber:
		return "number"
	case FieldDateTime:
		return "datetime"
	case FieldRelation:
		return "category"
	case FieldString:
		switch f.Name() {
		case "contentType":
			return "category"
		}
		return "text"
	}
	return "text"
}

func aggregateColumnInfo(entity EntityType, agg AggregateFunc) ColumnInfo {
	ci := ColumnInfo{Name: AggregateAlias(agg), Role: "aggregate", Kind: "number"}
	switch agg.Name {
	case "COUNT", "COUNT_IF":
		ci.Measure = "count"
	case "PERCENT":
		// A share of the whole result: a bin or period with no rows is 0%.
		ci.Measure = "percent"
		ci.Unit = "percent"
	case "PERCENT_IF":
		// A share within the group: a group with no rows has no share, so a
		// chart leaves its missing bins and periods blank instead of 0%.
		ci.Measure = "percent_if"
		ci.Unit = "percent"
	default:
		ci.Measure = "value"
	}
	if agg.Condition != nil {
		ci.Field = firstConditionField(agg.Condition)
		ci.Label = agg.ConditionText
	}
	if agg.Field != nil {
		ci.Field = agg.Field.Name()
		switch agg.Name {
		case "MIN", "MAX":
			if k := fieldKind(entity, agg.Field); k == "datetime" || k == "text" {
				ci.Kind = k
			}
		case "SUM", "AVG", "MEDIAN", "PERCENTILE", "IQR", "STDDEV", "STDDEV_POP":
			if agg.Field.Name() == "fileSize" {
				ci.Unit = "bytes"
			}
		}
		if (agg.Name == "MIN" || agg.Name == "MAX") && agg.Field.Name() == "fileSize" {
			ci.Unit = "bytes"
		}
	}
	return ci
}
