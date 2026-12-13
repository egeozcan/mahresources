/**
 * Submits one of the git forms on the plugin management page: install, check
 * for updates, and update.
 *
 * Each of these can take a while (a clone, a reload) and each can be refused for
 * a reason the operator needs to read in place: a bad URL, a name already taken,
 * an update that failed to load and was rolled back. A native POST would replace
 * the page with an error document, so the form is fetched instead and the
 * refusal is shown beside it. On success the page reloads, because every one of
 * these changes what the page lists. The form keeps its method and action, so
 * with JavaScript off the native POST and the server's redirect still work.
 *
 * The status and alert regions stay in the tree and only their text changes,
 * the same rule pluginSettings and pluginScheduleRun follow on this page.
 */
export function pluginGitAction() {
    return {
        busy: false,
        error: '',
        status: '',

        async submit(event) {
            const form = event.target;
            if (this.busy) return;
            this.busy = true;
            this.error = '';
            this.status = form.dataset.busyLabel || 'Working…';

            try {
                const response = await fetch(form.action, {
                    method: 'POST',
                    headers: {
                        'Content-Type': 'application/x-www-form-urlencoded',
                        // Without this the server answers with the redirect meant
                        // for the no-JavaScript path.
                        Accept: 'application/json',
                    },
                    body: new URLSearchParams(new FormData(form)).toString(),
                });
                const data = await readJSON(response);
                // A missing staged copy may have just been fetched again, or
                // another check may have replaced it. Show the current review
                // form without resubmitting the previous approval.
                const review = response.status === 409 && (data?.candidateChanged
                    || data?.requiresPermissionApproval || data?.requiresCommandConfirmation);
                if (!response.ok && !review) {
                    this.status = '';
                    this.error = (data && typeof data.error === 'string' && data.error)
                        || `The request failed (${response.status})`;
                    return;
                }
                this.status = review ? 'Refreshing the update for review…' : (form.dataset.doneLabel || 'Done. Reloading…');
                const name = (data && typeof data.name === 'string' && data.name)
                    || (data && data.update && data.update.name) || '';
                if (name) {
                    window.history.replaceState(null, '', `/plugins/manage#plugin-card-${encodeURIComponent(name)}`);
                }
                window.location.reload();
            } catch (err) {
                this.status = '';
                this.error = err.message;
            } finally {
                this.busy = false;
            }
        },
    };
}

async function readJSON(response) {
    const contentType = response.headers.get('Content-Type') || '';
    if (!contentType.includes('application/json')) return null;
    try {
        return await response.json();
    } catch {
        return null;
    }
}
