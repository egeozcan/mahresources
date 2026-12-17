package application_context

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"
	"unicode/utf8"

	"mahresources/auth"
	"mahresources/models"
	"mahresources/models/database_scopes"
	"mahresources/models/query_models"
	"mahresources/models/types"

	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// Logger provides a convenient interface for logging operations.
// It wraps the MahresourcesContext and provides convenience methods.
type Logger struct {
	ctx *MahresourcesContext
	// HTTP request context (optional, for capturing request details)
	request *http.Request
	// actor overrides the acting account (WithActor), for an event whose
	// account is not the request's principal: a login.
	actor *LogActor
	// noActor attributes entries to nobody (WithoutActor), whatever principal
	// the request carries: a rejected login authenticated no one.
	noActor bool
}

// LogActor is the account a log entry is attributed to.
type LogActor struct {
	UserID   uint
	Username string
}

// WithActor returns a Logger that attributes its entries to the given account
// instead of the bound or request principal.
func (l *Logger) WithActor(userID uint, username string) *Logger {
	cp := *l
	cp.actor = &LogActor{UserID: userID, Username: username}
	cp.noActor = false
	return &cp
}

// WithoutActor returns a Logger that attributes its entries to no account even
// when the request already carries a principal (the public login route is
// reachable with a stale cookie or token).
func (l *Logger) WithoutActor() *Logger {
	cp := *l
	cp.actor = nil
	cp.noActor = true
	return &cp
}

// logActor is the account an entry is attributed to: an explicit WithActor,
// else the context's bound principal, else the request's. The system
// principal, the auth-off super-user and a principal with no account attribute
// to nobody.
func (l *Logger) logActor() *LogActor {
	if l.noActor {
		return nil
	}
	if l.actor != nil {
		return l.actor
	}
	p := l.ctx.principal
	if p == nil && l.request != nil {
		p = auth.PrincipalFromContext(l.request.Context())
	}
	if p == nil || p.SuperUser || p.UserID == 0 {
		return nil
	}
	return &LogActor{UserID: p.UserID, Username: p.Username}
}

// Logger returns a Logger instance for the current context.
// If a request context has been set via SetRequestContext, it will be used.
func (ctx *MahresourcesContext) Logger() *Logger {
	return &Logger{ctx: ctx, request: ctx.currentRequest}
}

// LogFromRequest returns a Logger that captures HTTP request details.
func (ctx *MahresourcesContext) LogFromRequest(r *http.Request) *Logger {
	return &Logger{ctx: ctx, request: r}
}

// Info logs an informational message.
func (l *Logger) Info(action, entityType string, entityID *uint, entityName, message string, details map[string]interface{}) {
	l.log(models.LogLevelInfo, action, entityType, entityID, entityName, message, details)
}

// Warning logs a warning message.
func (l *Logger) Warning(action, entityType string, entityID *uint, entityName, message string, details map[string]interface{}) {
	l.log(models.LogLevelWarning, action, entityType, entityID, entityName, message, details)
}

// Error logs an error message.
func (l *Logger) Error(action, entityType string, entityID *uint, entityName, message string, details map[string]interface{}) {
	l.log(models.LogLevelError, action, entityType, entityID, entityName, message, details)
}

// log creates and persists a log entry.
// Errors are printed to stdout but never propagate to break main operations.
func (l *Logger) log(level, action, entityType string, entityID *uint, entityName, message string, details map[string]interface{}) {
	entry := models.LogEntry{
		CreatedAt:  time.Now(),
		Level:      level,
		Action:     action,
		EntityType: entityType,
		EntityID:   entityID,
		EntityName: truncateString(entityName, 255),
		Message:    truncateString(message, 1000),
	}

	// Convert details to JSON if provided
	if details != nil {
		jsonBytes, err := json.Marshal(details)
		if err != nil {
			fmt.Printf("Logger: failed to marshal details: %v\n", err)
		} else {
			entry.Details = types.JSON(jsonBytes)
		}
	}

	// Capture HTTP request details if available
	if l.request != nil {
		entry.RequestPath = truncateString(l.request.URL.Path, 500)
		entry.UserAgent = truncateString(l.request.UserAgent(), 500)
		entry.IPAddress = l.ctx.ClientIP(l.request)
	}

	// The entry describes a write that already committed, so the request's
	// cancellation is dropped: a client that disconnects after the commit must
	// not cost the write its audit row. No timeout is added: the insert may run
	// inside a live Postgres transaction (MergeResources' audit row), where a
	// deadline expiring mid-statement aborts the whole transaction.
	db := l.ctx.db
	base := context.Background()
	if db.Statement != nil && db.Statement.Context != nil {
		base = db.Statement.Context
	}
	db = db.WithContext(context.WithoutCancel(base))

	if actor := l.logActor(); actor != nil {
		id := actor.UserID
		entry.UserID = &id
		username := actor.Username
		if username == "" {
			// Principals built from an id alone (plugin and background actors)
			// carry no username; the entry still names the account.
			var u models.User
			if db.Select("username").Where("id = ?", id).Limit(1).Find(&u).Error == nil {
				username = u.Username
			}
		}
		entry.Username = username
	}

	// Save to database (fire-and-forget, errors logged to stdout)
	if err := db.Create(&entry).Error; err != nil {
		fmt.Printf("Logger: failed to write log entry: %v\n", err)
	}
}

// slowQueryLogBufferSize is the queue size between the database's slow-query
// logger and the goroutine that persists entries to the application log. When
// the buffer is full, entries are dropped: a slow database is exactly when
// slow queries fire most, and logging must never block or amplify that load.
const slowQueryLogBufferSize = 64

// slowQuerySQLDetailLimit caps the SQL text stored in LogEntry.Details.
const slowQuerySQLDetailLimit = 4000

// StartSlowQueryLogSink connects the database's slow-query logger to the
// application log: queries slower than the configured threshold are stored as
// warning LogEntry rows (entity type "sql"), reviewable at /logs. Inserts run
// asynchronously on a silenced session so they are never traced themselves.
func (ctx *MahresourcesContext) StartSlowQueryLogSink(slowLogger *models.SlowQueryLogger) {
	entries := make(chan models.SlowQueryEntry, slowQueryLogBufferSize)

	go func() {
		silentDb := ctx.db.Session(&gorm.Session{Logger: gormlogger.Discard, NewDB: true})
		for e := range entries {
			rows := fmt.Sprintf("%d", e.Rows)
			if e.Rows < 0 {
				rows = "?"
			}
			entry := models.LogEntry{
				CreatedAt:  time.Now(),
				Level:      models.LogLevelWarning,
				Action:     models.LogActionSystem,
				EntityType: "sql",
				Message:    truncateString(fmt.Sprintf("SLOW SQL (took %v, %s rows): %s", e.Elapsed.Round(time.Millisecond), rows, e.SQL), 1000),
			}
			details := map[string]interface{}{
				"sql":        truncateString(e.SQL, slowQuerySQLDetailLimit),
				"durationMs": e.Elapsed.Milliseconds(),
				"rows":       e.Rows,
			}
			if e.Source != "" {
				details["source"] = e.Source
			}
			if jsonBytes, err := json.Marshal(details); err == nil {
				entry.Details = types.JSON(jsonBytes)
			}
			if err := silentDb.Create(&entry).Error; err != nil {
				fmt.Printf("Logger: failed to write slow-query log entry: %v\n", err)
			}
		}
	}()

	slowLogger.SetSink(func(e models.SlowQueryEntry) {
		select {
		case entries <- e:
		default: // buffer full: drop rather than block the query path
		}
	})
}

// GetLogEntries retrieves log entries with filtering and pagination.
func (ctx *MahresourcesContext) GetLogEntries(offset, maxResults int, query *query_models.LogEntryQuery) ([]models.LogEntry, error) {
	var logs []models.LogEntry
	return logs, ctx.db.Scopes(database_scopes.LogEntryQuery(query, false)).
		Limit(maxResults).
		Offset(offset).
		Find(&logs).Error
}

// GetLogEntriesCount returns the total count of log entries matching the query.
func (ctx *MahresourcesContext) GetLogEntriesCount(query *query_models.LogEntryQuery) (int64, error) {
	var count int64
	return count, ctx.db.Model(&models.LogEntry{}).
		Scopes(database_scopes.LogEntryQuery(query, true)).
		Count(&count).Error
}

// GetLogEntry retrieves a single log entry by ID.
func (ctx *MahresourcesContext) GetLogEntry(id uint) (*models.LogEntry, error) {
	var log models.LogEntry
	return &log, ctx.db.First(&log, id).Error
}

// GetEntityHistory retrieves log entries for a specific entity with pagination.
func (ctx *MahresourcesContext) GetEntityHistory(entityType string, entityID uint, offset, limit int) ([]models.LogEntry, error) {
	var logs []models.LogEntry
	query := &query_models.EntityHistoryQuery{
		EntityType: entityType,
		EntityID:   entityID,
	}
	db := ctx.db.Scopes(database_scopes.EntityHistoryQuery(query))
	if limit > 0 {
		db = db.Limit(limit).Offset(offset)
	}
	return logs, db.Find(&logs).Error
}

// GetEntityHistoryCount returns the total count of log entries for a specific entity.
func (ctx *MahresourcesContext) GetEntityHistoryCount(entityType string, entityID uint) (int64, error) {
	var count int64
	query := &query_models.EntityHistoryQuery{
		EntityType: entityType,
		EntityID:   entityID,
	}
	return count, ctx.db.Model(&models.LogEntry{}).Scopes(database_scopes.EntityHistoryQuery(query, true)).Count(&count).Error
}

// CleanupOldLogs deletes log entries older than the specified number of days.
// Returns the number of deleted entries.
func (ctx *MahresourcesContext) CleanupOldLogs(daysToKeep int) (int64, error) {
	cutoffTime := time.Now().AddDate(0, 0, -daysToKeep)
	result := ctx.db.Where("created_at < ?", cutoffTime).Delete(&models.LogEntry{})
	return result.RowsAffected, result.Error
}

// Helper functions

// truncateString truncates a string to the specified max length in runes (not bytes).
// This safely handles multi-byte UTF-8 characters without splitting them.
func truncateString(s string, maxLen int) string {
	if utf8.RuneCountInString(s) <= maxLen {
		return s
	}
	runes := []rune(s)
	return string(runes[:maxLen])
}

// ClientIP returns the request's client IP, truncated to LogEntry.IPAddress's
// 45-character column limit. When trustProxy is set (the server sits directly
// behind one trusted reverse proxy) the RIGHTMOST X-Forwarded-For entry is used:
// it is the address the proxy itself saw or appended, whereas everything to its
// left was supplied by the client and is forgeable. All header lines are
// considered, because a proxy may add its hop as a separate line. The entry must
// parse as an IP, optionally with a port; otherwise (and when trustProxy is off) the host part of
// RemoteAddr is returned. X-Real-IP is never read: proxies such as Caddy pass a
// client-supplied one through unchanged.
func ClientIP(r *http.Request, trustProxy bool) string {
	if trustProxy {
		if hop := rightmostForwardedFor(r.Header.Values("X-Forwarded-For")); hop != "" {
			if addr, ok := parseForwardedHop(hop); ok {
				return truncateString(addr.Unmap().String(), 45)
			}
		}
	}
	ip := r.RemoteAddr
	if host, _, err := net.SplitHostPort(ip); err == nil {
		ip = host
	} else if strings.HasPrefix(ip, "[") {
		if idx := strings.LastIndex(ip, "]"); idx != -1 {
			ip = ip[1:idx]
		}
	} else if idx := strings.LastIndex(ip, ":"); idx != -1 {
		ip = ip[:idx]
	}
	return truncateString(ip, 45)
}

// RateLimitAddress names the client that an IP-keyed rate limit charges. IPv4
// (including the IPv4-mapped IPv6 form) stays the full address. Native IPv6 is
// masked to its /64, the smallest block one subscriber or VM normally holds,
// so rotating through one allocation does not mint fresh buckets. Audit rows
// and session IPs keep the full address from ClientIP; only limiter keys use
// this. A value that is not an IP is returned unchanged.
func RateLimitAddress(ip string) string {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	addr = addr.Unmap()
	if addr.Is4() {
		return addr.String()
	}
	prefix, err := addr.WithZone("").Prefix(64)
	if err != nil {
		return ip
	}
	return prefix.String()
}

// parseForwardedHop parses one X-Forwarded-For entry as an IP. Some proxies
// (Azure Application Gateway by default, IIS ARR when configured) append the
// client as "ip:port" or "[v6]:port", so when the entry is not a bare IP its
// host part is tried; it must still be a valid IP.
func parseForwardedHop(hop string) (netip.Addr, bool) {
	if addr, err := netip.ParseAddr(hop); err == nil {
		return addr, true
	}
	if host, _, err := net.SplitHostPort(hop); err == nil {
		if addr, err := netip.ParseAddr(host); err == nil {
			return addr, true
		}
	}
	return netip.Addr{}, false
}

// rightmostForwardedFor returns the last non-empty element across all
// X-Forwarded-For header lines, or "" if there is none.
func rightmostForwardedFor(lines []string) string {
	for i := len(lines) - 1; i >= 0; i-- {
		parts := strings.Split(lines[i], ",")
		for j := len(parts) - 1; j >= 0; j-- {
			if p := strings.TrimSpace(parts[j]); p != "" {
				return p
			}
		}
	}
	return ""
}

// ClientIP is ClientIP with this context's -trust-proxy-headers setting. A nil
// Config (bare test contexts) means trust off.
func (ctx *MahresourcesContext) ClientIP(r *http.Request) string {
	return ClientIP(r, ctx.Config != nil && ctx.Config.TrustProxyHeaders)
}

// AuditActor is who made request r, for settings-change audit entries: the
// client address and the request's account, if it has one.
func (ctx *MahresourcesContext) AuditActor(r *http.Request) AuditActor {
	a := AuditActor{IP: ctx.ClientIP(r)}
	if p := auth.PrincipalFromContext(r.Context()); p != nil && !p.SuperUser && p.UserID != 0 {
		a.UserID = p.UserID
		a.Username = p.Username
	}
	return a
}
