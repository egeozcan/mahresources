package mrql

import (
	"encoding/json"
	"testing"
)

func TestAggregatedColumnInfo(t *testing.T) {
	cases := []struct {
		query string
		want  string
	}{
		{`type = resource GROUP BY BIN(fileSize, 5mb) COUNT() PERCENT()`,
			`[{"name":"bin_fileSize","role":"key","kind":"bin","field":"fileSize","binWidth":5242880,"binDecimals":0,"unit":"bytes"},` +
				`{"name":"count","role":"aggregate","kind":"number","measure":"count"},` +
				`{"name":"percent","role":"aggregate","kind":"number","measure":"percent","unit":"percent"}]`},
		{`type = resource GROUP BY created.month MEDIAN(fileSize) VARIANCE(fileSize) AVG(meta.rating)`,
			`[{"name":"created.month","role":"key","kind":"date","field":"created","period":"month"},` +
				`{"name":"median_fileSize","role":"aggregate","kind":"number","field":"fileSize","measure":"value","unit":"bytes"},` +
				`{"name":"variance_fileSize","role":"aggregate","kind":"number","field":"fileSize","measure":"value"},` +
				`{"name":"avg_meta.rating","role":"aggregate","kind":"number","field":"meta.rating","measure":"value"}]`},
		{`type = resource GROUP BY BIN(meta.score, 0.25) COUNT_IF(tags IS EMPTY) AS untagged PERCENT_IF(contentType = "image/png") AS png_pct`,
			`[{"name":"bin_meta.score","role":"key","kind":"bin","field":"meta.score","binWidth":0.25,"binDecimals":2},` +
				`{"name":"untagged","role":"aggregate","kind":"number","field":"tags","measure":"count","label":"tags IS EMPTY"},` +
				`{"name":"png_pct","role":"aggregate","kind":"number","field":"contentType","measure":"percent_if","unit":"percent","label":"contentType = \"image/png\""}]`},
		{`type = resource COUNT() MIN(created) PERCENTILE(width, 90)`,
			`[{"name":"count","role":"aggregate","kind":"number","measure":"count"},` +
				`{"name":"min_created","role":"aggregate","kind":"datetime","field":"created","measure":"value"},` +
				`{"name":"p90_width","role":"aggregate","kind":"number","field":"width","measure":"value"}]`},
		{`type = note GROUP BY noteType COUNT()`,
			`[{"name":"noteType","role":"key","kind":"category","field":"noteType"},` +
				`{"name":"count","role":"aggregate","kind":"number","measure":"count"}]`},
		{`type = resource GROUP BY contentType MIN(tags.count) AS fewest MAX(tags.count) AS most`,
			`[{"name":"contentType","role":"key","kind":"category","field":"contentType"},` +
				`{"name":"fewest","role":"aggregate","kind":"number","field":"tags.count","measure":"value"},` +
				`{"name":"most","role":"aggregate","kind":"number","field":"tags.count","measure":"value"}]`},
		{`type = resource GROUP BY tags.count COUNT(DISTINCT meta.camera)`,
			`[{"name":"tags.count","role":"key","kind":"number","field":"tags.count"},` +
				`{"name":"count_distinct_meta.camera","role":"aggregate","kind":"number","field":"meta.camera","measure":"count"}]`},
	}
	for _, c := range cases {
		q := parseValidated(t, c.query)
		got, err := json.Marshal(AggregatedColumnInfo(q))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != c.want {
			t.Errorf("%s\n got  %s\n want %s", c.query, got, c.want)
		}
	}
	if AggregatedColumnInfo(parseValidated(t, `type = resource GROUP BY contentType`)) != nil {
		t.Error("a bucketed query has no columnInfo")
	}
}
