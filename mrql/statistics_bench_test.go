package mrql

import (
	"testing"

	"gorm.io/gorm"
)

// 100,000 resources whose sizes are a permutation-like spread (i*7919 mod
// 100003, all distinct), so the exact median and p90 are computable in Go.
const statBigRows = 100_000

func loadBigStatSet(t testing.TB, db *gorm.DB, postgres bool) []float64 {
	t.Helper()
	if err := db.Exec(`DELETE FROM resource_tags`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`DELETE FROM resources`).Error; err != nil {
		t.Fatal(err)
	}
	insert := `WITH RECURSIVE s(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM s WHERE i < ` + "100000" + `)
		INSERT INTO resources (id, name, content_type, file_size, meta, created_at, updated_at)
		SELECT i, 'r', 'image/png', (i*7919) % 100003, '{}', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP FROM s`
	if postgres {
		insert = `INSERT INTO resources (id, name, content_type, file_size, meta, created_at, updated_at)
		SELECT i, 'r', 'image/png', (i*7919) % 100003, '{}', now(), now() FROM generate_series(1, 100000) AS i`
	}
	if err := db.Exec(insert).Error; err != nil {
		t.Fatal(err)
	}
	sizes := make([]float64, statBigRows)
	for i := 1; i <= statBigRows; i++ {
		sizes[i-1] = float64((int64(i) * 7919) % 100003)
	}
	return sizes
}

func runMedian100kCorrect(t *testing.T, db *gorm.DB, postgres bool) {
	sizes := loadBigStatSet(t, db, postgres)
	row := statOne(t, db, `type = resource MEDIAN(fileSize) PERCENTILE(fileSize, 90) IQR(fileSize) STDDEV_POP(fileSize)`)
	expectNear(t, row, "median_fileSize", refPercentile(sizes, 50))
	expectNear(t, row, "p90_fileSize", refPercentile(sizes, 90))
	expectNear(t, row, "iqr_fileSize", ptr(*refPercentile(sizes, 75)-*refPercentile(sizes, 25)))
	expectNear(t, row, "stddev_pop_fileSize", refStddev(sizes, false))
}

func TestMedian100kCorrect_SQLite(t *testing.T) { runMedian100kCorrect(t, setupTestDB(t), false) }

func benchMedian(b *testing.B, db *gorm.DB, postgres bool) {
	loadBigStatSet(b, db, postgres)
	q, err := Parse(`type = resource MEDIAN(fileSize)`)
	if err != nil {
		b.Fatal(err)
	}
	q.EntityType = ExtractEntityType(q)
	if err := Validate(q); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := TranslateGroupBy(q, db, TranslateOptions{}); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkMRQLMedian100k(b *testing.B) { benchMedian(b, setupTestDB(b), false) }
