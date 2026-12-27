/**
 * Alpine.js component for the Schema Conflicts panel on Category,
 * Resource Category, and Note Type detail pages.
 *
 * Polls GET /v1/{carrierApi}/schemaConflicts while a background scan is
 * pending or running (bounded retries, paused when hidden, cleaned up on
 * destroy), supports keyset pagination, and triggers on-demand rechecks via
 * POST /v1/{carrierApi}/checkSchemaConflicts.
 */
export function schemaConflictStatus(config = {}) {
  const MAX_POLLS = 60;
  const POLL_INTERVAL_MS = 2500;

  let initial = null;
  if (typeof config.initialJson === 'string' && config.initialJson) {
    try {
      initial = JSON.parse(config.initialJson);
    } catch {
      initial = null;
    }
  }
  const initialCS = initial?.checkState || {};

  return {
    carrierApi: config.carrierApi || 'category',
    carrierId: Number(config.carrierId) || 0,
    entityUrlBase: config.entityUrlBase || '/group',
    entityEditBase: config.entityEditBase || '/group/edit',
    canRecheck: Boolean(config.canRecheck),

    status: config.initialStatus ?? initialCS.status ?? 'idle',
    hasConcrete: Boolean(config.hasConcrete ?? initialCS.hasConcrete),
    totalConflicts: Number(config.totalConflicts ?? initial?.totalConflicts) || 0,
    checkedCount: config.checkedCount ?? initialCS.checkedCount ?? null,
    totalCount: config.totalCount ?? initialCS.totalCount ?? null,
    jobId: config.jobId ?? initialCS.jobId ?? '',
    canViewJob: Boolean(config.canViewJob ?? initialCS.canViewJob),
    lastError: config.lastError ?? initialCS.lastError ?? '',
    hasMore: Boolean(config.hasMore ?? initial?.hasMore),
    nextAfterId: Number(config.nextAfterId ?? initial?.nextAfterId) || 0,
    conflicts: Array.isArray(config.conflicts)
      ? config.conflicts
      : (Array.isArray(initial?.conflicts) ? initial.conflicts : []),

    rechecking: false,
    loadingMore: false,
    actionError: '',
    announcement: '',

    _pollTimer: null,
    _pollCount: 0,
    _destroyed: false,

    init() {
      if (this.isScanning) {
        this._schedulePoll();
      }
    },

    destroy() {
      this._destroyed = true;
      this._stopPoll();
    },

    get isScanning() {
      return this.status === 'pending' || this.status === 'running';
    },

    get progressText() {
      if (this.checkedCount !== null && this.totalCount !== null && this.totalCount > 0) {
        return `Checked ${this.checkedCount} of ${this.totalCount} records`;
      }
      if (this.status === 'pending') return 'Queued for scanning...';
      if (this.status === 'running') return 'Scanning existing records...';
      return '';
    },

    _stopPoll() {
      if (this._pollTimer) {
        clearTimeout(this._pollTimer);
        this._pollTimer = null;
      }
    },

    _schedulePoll() {
      this._stopPoll();
      if (this._destroyed || this._pollCount >= MAX_POLLS) return;
      this._pollTimer = setTimeout(() => {
        if (this._destroyed) return;
        if (document.visibilityState === 'hidden') {
          this._schedulePoll();
          return;
        }
        this._pollCount++;
        void this.refresh();
      }, POLL_INTERVAL_MS);
    },

    async refresh() {
      if (!this.carrierId || this._destroyed) return;
      try {
        const resp = await fetch(`/v1/${this.carrierApi}/schemaConflicts?id=${this.carrierId}&limit=50`, {
          headers: { Accept: 'application/json' },
        });
        if (!resp.ok) return;
        const data = await resp.json();
        const prevStatus = this.status;
        const cs = data.checkState || {};
        this.status = cs.status || 'idle';
        this.hasConcrete = Boolean(cs.hasConcrete);
        this.checkedCount = cs.checkedCount ?? null;
        this.totalCount = cs.totalCount ?? null;
        this.jobId = cs.jobId || '';
        this.canViewJob = Boolean(cs.canViewJob);
        this.lastError = cs.lastError || '';
        this.totalConflicts = Number(data.totalConflicts) || 0;
        this.hasMore = Boolean(data.hasMore);
        this.nextAfterId = Number(data.nextAfterId) || 0;
        this.conflicts = Array.isArray(data.conflicts) ? data.conflicts : [];

        // Announce state transitions only (never on identical poll ticks).
        if (prevStatus !== this.status && !this.isScanning) {
          if (this.status === 'failed') {
            this.announcement = 'Concrete schema check failed.';
          } else if (this.totalConflicts === 0) {
            this.announcement = 'Concrete schema check complete. No conflicts found.';
          } else {
            this.announcement = `Concrete schema check complete. ${this.totalConflicts} conflicting record${this.totalConflicts === 1 ? '' : 's'} found.`;
          }
        }

        if (this.isScanning) {
          this._schedulePoll();
        } else {
          this._stopPoll();
        }
      } catch {
        if (this.isScanning) {
          this._schedulePoll();
        }
      }
    },

    async recheck() {
      if (!this.carrierId || this.rechecking) return;
      this.rechecking = true;
      this.actionError = '';
      this._pollCount = 0;
      try {
        const resp = await fetch(`/v1/${this.carrierApi}/checkSchemaConflicts?id=${this.carrierId}`, {
          method: 'POST',
          headers: { Accept: 'application/json', 'Content-Type': 'application/json' },
          body: JSON.stringify({ id: this.carrierId }),
        });
        const data = await resp.json().catch(() => ({}));
        if (!resp.ok) {
          this.actionError = data.error || `Recheck failed (HTTP ${resp.status})`;
          return;
        }
        if (data.inline) {
          this.announcement = data.totalConflicts === 0
            ? 'Concrete schema check complete. No conflicts found.'
            : `Concrete schema check complete. ${data.totalConflicts} conflicting record${data.totalConflicts === 1 ? '' : 's'} found.`;
        } else {
          this.announcement = 'Concrete schema check queued.';
        }
        await this.refresh();
      } catch (err) {
        this.actionError = err instanceof Error ? err.message : 'Recheck failed';
      } finally {
        this.rechecking = false;
      }
    },

    async loadMore() {
      if (!this.hasMore || !this.nextAfterId || this.loadingMore) return;
      this.loadingMore = true;
      this.actionError = '';
      try {
        const resp = await fetch(
          `/v1/${this.carrierApi}/schemaConflicts?id=${this.carrierId}&afterId=${this.nextAfterId}&limit=50`,
          { headers: { Accept: 'application/json' } }
        );
        if (!resp.ok) return;
        const data = await resp.json();
        const extra = Array.isArray(data.conflicts) ? data.conflicts : [];
        this.conflicts = [...this.conflicts, ...extra];
        this.hasMore = Boolean(data.hasMore);
        this.nextAfterId = Number(data.nextAfterId) || 0;
        this.totalConflicts = Number(data.totalConflicts) || this.totalConflicts;
      } finally {
        this.loadingMore = false;
      }
    },

    formatViolation(v) {
      if (!v) return '';
      return v.path ? `${v.path}: ${v.message}` : v.message;
    },
  };
}
