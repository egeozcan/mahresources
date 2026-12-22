package application_context

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"mahresources/mrql"
)

const (
	MaxMRQLGenerationPromptLength        = 2000
	MaxMRQLGeneratedQueryLength          = 2000
	MaxMRQLGeneratedExplanationLength    = 1000
	DefaultDeepSeekMRQLGenerationModel   = "deepseek-flash"
	DefaultDeepSeekMRQLGenerationTimeout = 20 * time.Second
)

var (
	ErrMRQLGenerationNotConfigured = errors.New("mrql generation is not configured")
	ErrMRQLGenerationBadRequest    = errors.New("bad mrql generation request")
	ErrMRQLGenerationProvider      = errors.New("mrql generation provider error")
	ErrMRQLGenerationTimeout       = errors.New("mrql generation provider timeout")
)

type MRQLGenerationConfig struct {
	APIKey string
	// KeyOptional lets a generator run without APIKey: the custom provider's
	// server may need none, and the runtime has checked its endpoint instead.
	KeyOptional bool
	Model       string
	Timeout     time.Duration
	// Postgres gates dialect-specific syntax in the generation prompt (the regex
	// match operator ~* is PostgreSQL-only), so the model is never taught syntax
	// the deployment would reject.
	Postgres bool
}

type MRQLGenerationResult struct {
	Query       string           `json:"query"`
	Explanation string           `json:"explanation"`
	Valid       bool             `json:"valid"`
	Errors      []map[string]any `json:"errors"`
}

type MRQLGenerator interface {
	GenerateMRQL(ctx context.Context, prompt string) (*MRQLGenerationResult, error)
}

type providerMRQLDraft struct {
	Query       string
	Explanation string
}

type MRQLDraftProvider interface {
	GenerateDraft(ctx context.Context, prompt string) (providerMRQLDraft, error)
}

type defaultMRQLGenerator struct {
	provider MRQLDraftProvider
	config   MRQLGenerationConfig
}

func NewMRQLGenerator(provider MRQLDraftProvider, cfg MRQLGenerationConfig) MRQLGenerator {
	if cfg.Model == "" {
		cfg.Model = DefaultDeepSeekMRQLGenerationModel
	}
	if cfg.Timeout == 0 {
		cfg.Timeout = DefaultDeepSeekMRQLGenerationTimeout
	}
	return &defaultMRQLGenerator{provider: provider, config: cfg}
}

func (g *defaultMRQLGenerator) GenerateMRQL(ctx context.Context, prompt string) (*MRQLGenerationResult, error) {
	if (strings.TrimSpace(g.config.APIKey) == "" && !g.config.KeyOptional) || g.provider == nil {
		return nil, ErrMRQLGenerationNotConfigured
	}
	prompt = strings.TrimSpace(prompt)
	if prompt == "" || len(prompt) > MaxMRQLGenerationPromptLength {
		return nil, fmt.Errorf("%w: prompt must be between 1 and %d characters", ErrMRQLGenerationBadRequest, MaxMRQLGenerationPromptLength)
	}

	callCtx, cancel := context.WithTimeout(ctx, g.config.Timeout)
	defer cancel()

	draft, err := g.provider.GenerateDraft(callCtx, buildMRQLGenerationPrompt(prompt, g.config.Postgres))
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(callCtx.Err(), context.DeadlineExceeded) {
			return nil, ErrMRQLGenerationTimeout
		}
		return nil, fmt.Errorf("%w: %v", ErrMRQLGenerationProvider, err)
	}

	query := strings.TrimSpace(draft.Query)
	explanation := strings.TrimSpace(draft.Explanation)
	if query == "" || len(query) > MaxMRQLGeneratedQueryLength ||
		explanation == "" || len(explanation) > MaxMRQLGeneratedExplanationLength {
		return nil, fmt.Errorf("%w: provider returned an invalid draft shape", ErrMRQLGenerationProvider)
	}

	result := &MRQLGenerationResult{
		Query:       query,
		Explanation: explanation,
		Valid:       true,
		Errors:      []map[string]any{},
	}

	parsed, parseErr := mrql.Parse(query)
	if parseErr != nil {
		result.Valid = false
		result.Errors = []map[string]any{{"message": parseErr.Error()}}
		return result, nil
	}
	if validateErr := mrql.Validate(parsed); validateErr != nil {
		result.Valid = false
		result.Errors = []map[string]any{{"message": validateErr.Error()}}
		return result, nil
	}
	if lintErrs := mrql.LintGeneratedQuery(parsed); len(lintErrs) > 0 {
		result.Valid = false
		result.Errors = lintErrs
	}
	return result, nil
}

func buildMRQLGenerationPrompt(userPrompt string, postgres bool) string {
	lines := []string{
		"Generate one Mahresources MRQL query from the user request.",
		"Return strict JSON only with keys query and explanation.",
		"Use only MRQL syntax rules and values explicitly present in the user request.",
		"Do not use local tags, categories, note types, group names, filenames, metadata keys, or other local vocabulary unless the user typed them.",
		"Prefer the simplest valid query that answers the request.",
	}
	lines = append(lines, mrqlLanguageReferenceLines()...)
	lines = append(lines, "Add LIMIT 50 for broad queries unless the user asks for another small limit.")
	lines = append(lines, mrqlExampleLines()...)

	// Regex match (~*) is PostgreSQL-only; only teach it on Postgres deployments.
	if postgres {
		lines = append(lines, mrqlRegexReferenceLine, mrqlRegexExampleLine)
	}

	lines = append(lines, "User request: "+userPrompt)
	return strings.Join(lines, "\n")
}

// MRQLLanguageReference is the generation prompt's syntax rules and example
// mappings, without its instructions about the reply, for a model that writes
// MRQL itself (the MCP server's mrql_reference tool). The regex operator is
// taught only on PostgreSQL, as in the prompt.
func MRQLLanguageReference(postgres bool) []string {
	lines := append([]string{}, mrqlLanguageReferenceLines()...)
	if postgres {
		lines = append(lines, mrqlRegexReferenceLine)
	}
	lines = append(lines, mrqlExampleLines()...)
	if postgres {
		lines = append(lines, mrqlRegexExampleLine)
	}
	return lines
}

// mrqlRegexExampleLine is the regex example mapping, PostgreSQL only.
const mrqlRegexExampleLine = "resources whose name matches regex <regex> -> type = resource AND name ~* \"<regex>\" LIMIT 50"

// mrqlRegexReferenceLine teaches the regex operator, which only PostgreSQL
// deployments accept.
const mrqlRegexReferenceLine = "Use field ~* \"<regex>\" (or !~* for negation) for a case-insensitive POSIX regex match on string or meta fields (e.g. name ~* \"^IMG_[0-9]{4}\"). The pattern is a real regex: no * or ? wildcard shortcuts."

// mrqlLanguageReferenceLines are the MRQL syntax rules, shared by the
// standalone MRQL generator and the template generation prompt. Neither
// dialect-specific syntax nor any instruction about the reply is here.
func mrqlLanguageReferenceLines() []string {
	return []string{
		"Clause order: expression, SCOPE, GROUP BY, ORDER BY, LIMIT, OFFSET.",
		"Inside the expression, scope = \"<group>\" tests a group and everything below it. It takes =, !=, IN and NOT IN only. Use it to leave a group out or name several; use the SCOPE clause to restrict the whole query to one group.",
		"Start with type = resource, type = note, or type = group when using entity-specific fields.",
		"Common fields: " + mrqlFieldList(mrql.EntityUnspecified) + ", meta.<key>, TEXT.",
		"Resource fields: " + mrqlFieldList(mrql.EntityResource) + ".",
		"Note fields: " + mrqlFieldList(mrql.EntityNote) + ".",
		"Group fields: " + mrqlFieldList(mrql.EntityGroup) + ".",
		"Strings must be double-quoted.",
		"Valid operators are =, !=, ~, !~, >, >=, <, <=, IN, NOT IN, IS EMPTY, IS NOT EMPTY, IS NULL, and IS NOT NULL.",
		"Never use HAS, CONTAINS, LIKE, MATCH, includes, or other natural-language operators.",
		"Use TEXT only as TEXT ~ \"plain words\" with at least one alphanumeric word. A * at the end of a word matches the start of a word (TEXT ~ \"photogr*\"); it has no other wildcard.",
		"Use contentType ~ \"image/*\" for MIME patterns.",
		"Relations use names with =, !=, ~, !~; use IS EMPTY/IS NOT EMPTY for missing/present relations.",
		"Use tags = \"tag-name\" for a single tag. Use tags IN (\"a\", \"b\") for multiple tags.",
		"Use tags/groups IN (\"a\", \"b\") only for tags, groups, or group; do not use IN for owner, parent, or children.",
		"On groups, ownResources and ownNotes are what the group holds (its files and notes); resources and notes are only related items. \"In the group\", \"empty\" and \"biggest\" mean the own fields.",
		"Use meta.<key> for metadata only when the user names the key.",
		"Dates: \"2026-07-14\", \"2026-07\" and \"2026\" are the whole day, month or year. So are TODAY(), YESTERDAY(), TOMORROW() and THIS_, LAST_ or NEXT_ followed by WEEK(), MONTH() or YEAR(), such as LAST_WEEK(). With any of them = means during, >= since the start, <= through the end, < before and > after the end. -30d (ago) and +7d (from now) with d, w, m or y are moments on date fields and whole days on meta.<key>. Never write natural-language dates or hours.",
		"category and noteType match by name in quotes or by numeric ID: category = \"Photos\", noteType IN (\"Meeting\", 7). Use >, >=, <, <= only with an ID.",
		"For resources, the resource category field is category. Do not emit resourceCategory.",
		"Use <relation>.count with =, !=, >, >=, <, <= to compare relation sizes (e.g. tags.count = 0, ownResources.count >= 100); also valid in ORDER BY. Never count owner or parent.",
		"GROUP BY requires explicit type. Use COUNT() for aggregate counts.",
		"Aggregates written right after the filter, with no GROUP BY, are a summary: one row about the whole filtered set (e.g. type = resource COUNT() MEDIAN(fileSize)). A summary needs an explicit type, returns one row, and needs no LIMIT.",
		"Aggregate functions: COUNT(), COUNT(field), COUNT(DISTINCT field), SUM, AVG, MIN, MAX, MEDIAN, IQR, STDDEV, VARIANCE (sample statistics), STDDEV_POP, VARIANCE_POP (population statistics), PERCENTILE(field, p) with p a plain number from 0 to 100, PERCENT(), PERCENT(field), COUNT_IF(condition) and PERCENT_IF(condition). MEDIAN, PERCENTILE, IQR, STDDEV and VARIANCE take numbers only: id, fileSize, width, height, meta.<key> or <relation>.count; use MIN/MAX for dates.",
		"Aggregate output keys are count, sum_fileSize, avg_width, median_fileSize, p90_fileSize (PERCENTILE(fileSize, 90)), iqr_width, stddev_meta.rating, percent, percent_fileSize, count_if_tags and percent_if_tags (the first field in the condition). ORDER BY uses them. Add AS name after an aggregate to choose its key (COUNT() AS n); HAVING repeats the aggregate and never uses an alias.",
		"PERCENT() is a group's share of all rows. PERCENT_IF(condition) is the share of the group's own rows that meet the condition (e.g. GROUP BY contentType PERCENT_IF(tags IS EMPTY)); COUNT_IF(condition) is the count. The condition is a filter expression without type.",
		"Use GROUP BY BIN(field, width) for a histogram of a numeric field (id, fileSize, width, height, meta.<key>, <relation>.count). The width is a positive number; size units such as 5mb are valid only for fileSize. The key is named bin_<field>. GROUP BY tags.count gives the exact distribution of relation counts. AVG(tags.count) is the average number of tags.",
		"After GROUP BY aggregates, use HAVING with aggregate functions to filter buckets (e.g. GROUP BY hash COUNT() HAVING COUNT() > 1). A summary may use HAVING too. HAVING never uses plain fields.",
		"GROUP BY supports date buckets created.day, created.week, created.month, created.year (same for updated). Date buckets are valid only in GROUP BY and its ORDER BY, never in the filter expression.",
		"notes.<field>, groups.<field> and resources.<field> (on groups also ownNotes.<field>, ownResources.<field>) test one field of linked items: a scalar, tags or meta.<key>, e.g. notes.noteType = \"Meeting\". Exactly one step, filters only. True when any linked item matches; != and !~ mean none does. tags has no fields: use tags = \"x\", never tags.name.",
		"Use ancestors.<group field> or descendants.<group field> for recursive hierarchy checks at any depth (e.g. ancestors.name = \"Archive\", descendants.tags = \"wip\", ancestors.meta.region = \"eu\"). ancestors/descendants are strict (they exclude the item's own group); combine with owner./parent. to include it. They take exactly one group leaf field, never IN, IS EMPTY, ORDER BY, or GROUP BY.",
		"SIMILAR TO resource(<id>) matches resources perceptually similar to resource <id> (resource entity only, requires a numeric ID). Optional WITHIN <0-11> tightens the max distance (2 = near-duplicates). ORDER BY distance ASC sorts nearest first and requires exactly one SIMILAR TO.",
		"Use field BETWEEN <lo> AND <hi> (or field NOT BETWEEN <lo> AND <hi>) for an inclusive range on dates (the whole last day, month or year is included), numbers (including size units like 1mb), or strings. Bounds may be dates, numbers, relative dates, or functions.",
		"Use ORDER BY RANDOM() for a random order or random sample (often with LIMIT). RANDOM() takes no direction and cannot be used with GROUP BY.",
		"Use ORDER BY RANK to sort by full-text relevance (most relevant first). RANK requires exactly one TEXT ~ predicate, a single entity type, and no GROUP BY.",
	}
}

// mrqlFieldList lists an entity's MRQL fields from mrql/fields.go, so a new
// field reaches the prompt. An alias, a field over the same column as one
// before it, is written beside it: groups/group.
func mrqlFieldList(entityType mrql.EntityType) string {
	var names []string
	column := map[string]int{}
	for _, name := range mrql.FieldNames(entityType) {
		def, _ := mrql.LookupField(entityType, name)
		if i, ok := column[def.Column]; ok {
			names[i] += "/" + name
			continue
		}
		column[def.Column] = len(names)
		names = append(names, name)
	}
	return strings.Join(names, ", ")
}

// mrqlExampleLines map requests to queries, with placeholders.
func mrqlExampleLines() []string {
	return []string{
		"Example mappings use <placeholders>; replace them with user-provided values and never emit the placeholder tokens.",
		"images with tag <tag> -> type = resource AND contentType ~ \"image/*\" AND tags = \"<tag>\" LIMIT 50",
		"resources attached to a <note type> note -> type = resource AND notes.noteType = \"<note type>\" LIMIT 50",
		"resources whose owner has tag <tag> -> type = resource AND owner.tags = \"<tag>\" LIMIT 50",
		"notes about <text> -> type = note AND TEXT ~ \"<text>\" LIMIT 50",
		"notes of type <note type> -> type = note AND noteType = \"<note type>\" LIMIT 50",
		"groups named <name> -> type = group AND name ~ \"<name>*\" LIMIT 50",
		"duplicate resources by hash -> type = resource GROUP BY hash COUNT() HAVING COUNT() > 1 ORDER BY count DESC LIMIT 50",
		"resources added last week -> type = resource AND created = LAST_WEEK() LIMIT 50",
		"notes changed yesterday or today -> type = note AND updated >= YESTERDAY() LIMIT 50",
		"notes ending in the next 7 days -> type = note AND endDate >= TODAY() AND endDate <= +7d ORDER BY endDate ASC LIMIT 50",
		"notes per month -> type = note GROUP BY created.month COUNT() ORDER BY created.month ASC LIMIT 50",
		"resources without notes -> type = resource AND notes IS EMPTY LIMIT 50",
		"groups with at least <n> resources -> type = group AND ownResources.count >= <n> ORDER BY ownResources.count DESC LIMIT 50",
		"empty groups -> type = group AND ownResources IS EMPTY AND ownNotes IS EMPTY AND children IS EMPTY LIMIT 50",
		"untagged resources -> type = resource AND tags.count = 0 LIMIT 50",
		"resources anywhere under a group named <name> -> type = resource AND ancestors.name = \"<name>\" LIMIT 50",
		"groups containing a descendant tagged <tag> -> type = group AND descendants.tags = \"<tag>\" LIMIT 50",
		"resources outside the group <name> and everything below it -> type = resource AND scope != \"<name>\" LIMIT 50",
		"resources similar to resource <id> -> type = resource AND SIMILAR TO resource(<id>) ORDER BY distance ASC LIMIT 50",
		"near-duplicates of resource <id> -> type = resource AND SIMILAR TO resource(<id>) WITHIN 2 ORDER BY distance ASC LIMIT 50",
		"photos created between <date1> and <date2> -> type = resource AND contentType ~ \"image/*\" AND created BETWEEN \"<date1>\" AND \"<date2>\" LIMIT 50",
		"<n> random untagged resources -> type = resource AND tags.count = 0 ORDER BY RANDOM() LIMIT <n>",
		"most relevant notes about <text> -> type = note AND TEXT ~ \"<text>\" ORDER BY RANK LIMIT 50",
		"median and 90th percentile file size of images -> type = resource AND contentType ~ \"image/*\" COUNT() MEDIAN(fileSize) PERCENTILE(fileSize, 90)",
		"file size histogram in 5 MB bins -> type = resource GROUP BY BIN(fileSize, 5mb) COUNT() ORDER BY bin_fileSize ASC LIMIT 50",
		"average number of tags per resource -> type = resource AVG(tags.count)",
		"how many resources are there at each tag count -> type = resource GROUP BY tags.count COUNT() ORDER BY tags.count ASC LIMIT 50",
		"share of untagged resources for each content type -> type = resource GROUP BY contentType COUNT() PERCENT_IF(tags IS EMPTY) AS untagged_pct ORDER BY untagged_pct DESC LIMIT 50",
		"count and total size of resources per year -> type = resource GROUP BY created.year COUNT() SUM(fileSize) ORDER BY created.year ASC LIMIT 50",
		"median image width per year -> type = resource AND contentType ~ \"image/*\" GROUP BY created.year MEDIAN(width) ORDER BY created.year ASC LIMIT 50",
		"standard deviation of the rating meta key -> type = resource STDDEV(meta.rating)",
		"each content type's share of all resources -> type = resource GROUP BY contentType COUNT() PERCENT() ORDER BY count DESC LIMIT 50",
	}
}
