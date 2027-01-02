// Requests to /v1/assistant. A refusal is thrown with the server's sentence for the person.

export class AssistantRefusal extends Error {
    constructor(code, message) {
        super(message);
        this.code = code;
    }
}

export async function ask(path, { method = 'GET', body, form, signal } = {}) {
    let response;
    let answer;
    try {
        response = await fetch(`/v1/assistant${path}`, {
            method,
            signal,
            headers: { Accept: 'application/json', ...(body ? { 'Content-Type': 'application/json' } : {}) },
            body: body ? JSON.stringify(body) : form,
        });
        answer = await response.json().catch(() => null);
    } catch (error) {
        if (signal?.aborted) throw error;
        throw new AssistantRefusal('offline', 'The server cannot be reached.');
    }
    if (response.ok && answer) return answer;
    if (response.status === 401) throw new AssistantRefusal('signed_out', 'You were signed out. Sign in and go on here.');
    throw new AssistantRefusal(answer?.code || 'failed', answer?.error || `This did not work (${response.status}).`);
}
