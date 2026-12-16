---
title: mr auth login
description: Authenticate and store an API token
sidebar_label: login
---

# mr auth login

Authenticate with a username and password, mint a personal API token, and store it in the credentials file. The server must be running with `-auth`; with authentication disabled every caller is already an implicit administrator with no account of its own, and the mint step answers HTTP 400. The token is written to `$MR_TOKEN_FILE`, or `$XDG_CONFIG_HOME/mahresources/token`, or `~/.config/mahresources/token`, mode 0600 and keyed by the server's origin, so a token stored for one server is never sent to another (a redirect to a different origin is refused). The temporary login session is signed out once the token is minted; the token itself stays valid. Subsequent mr commands read that token automatically; override it any time with the MR_TOKEN environment variable. Without --password, a terminal prompts for the password without echo; --password-stdin reads it from the first line of standard input instead. A --password value is visible in shell history and the process list.

## Usage

```bash
mr auth login
```

## Examples

**Log in to the default server (prompts for the password)**

```bash
mr auth login --username alice
```

**Log in to a specific server and name the token**

```bash
mr --server https://mr.example.com auth login --username alice --name laptop
```

**Log in from a script**

```bash
mr auth login --username alice --password-stdin < ~/.config/mr-password
```


## Flags

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--username` | string | `` | Account username |
| `--password` | string | `` | Account password. Visible in shell history and the process list; prefer --password-stdin or the prompt |
| `--password-stdin` | bool | `false` | Read the password from the first line of standard input. Required on platforms without a no-echo terminal prompt (Windows); there it must be piped, not typed |
| `--name` | string | `mr cli` | Label for the minted API token |
### Inherited global flags

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool | `false` | Output raw JSON |
| `--no-header` | bool | `false` | Omit table headers |
| `--page` | int | `1` | Page number for list commands (default page size: 50) |
| `--quiet` | bool | `false` | Only output IDs |
| `--server` | string | `http://localhost:8181` | mahresources server URL (env: MAHRESOURCES_URL) |
## Exit Codes

0 success; 1 error (login failed, network error, or not authenticated)