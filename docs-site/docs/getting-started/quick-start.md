---
sidebar_position: 2
---

# Quick Start

Get up and running in under a minute.

## Ephemeral Mode (Try It Out)

Ephemeral mode uses transient storage. Uploaded files stay in memory and are lost when the server stops, and the SQLite database is a scratch file, `<random>.db`, in a private directory of the system temp directory (`$TMPDIR`, or `/tmp` when it is unset) named `mahresources-ephemeral-<uid>`, beside a `<random>.lock` file the server keeps locked while it runs. The server deletes the database, its `-wal` and `-shm` files and the lock file on a graceful shutdown (SIGINT or SIGTERM). A server that was killed cannot, but its lock goes with it, so on Linux and macOS every ephemeral start deletes, in that directory, the files of any database whose lock file no process holds. A file there without a lock file is left alone. Older releases put the database at `/tmp/mahresources_ephemeral_<pid>.db` and never deleted it; nothing removes those automatically, since a name alone does not prove where a file came from. Once no older server is running, delete them by hand.

```bash
./mahresources -ephemeral -bind-address=:8181
```

`-bind-address` (or `BIND_ADDRESS`) has no default: without it the server listens on port 80, which normally fails for a non-root user.

Open [http://localhost:8181](http://localhost:8181) in your browser.

## Your First Upload

1. Navigate to **Resources** in the top navigation bar
2. Click the **Create** button
3. Select a file to upload
4. Add a name and optional description
5. Click **Save**

The file is stored and indexed. Images get automatic thumbnails.

## Your First Note

1. Navigate to **Notes** in the top navigation bar
2. Click the **Create** button
3. Enter a title and text
4. Optionally select a Note Type (you can create one under **Note Types** in the Admin menu)
5. Click **Save**

## Persistent Setup

To keep data between restarts, configure a database and file path.

### SQLite (Recommended for Getting Started)

```bash
./mahresources \
  -db-type=SQLITE \
  -db-dsn=./mahresources.db \
  -file-save-path=./files \
  -bind-address=:8181
```

This creates:
- `mahresources.db` - SQLite database for all metadata
- `files/` - Directory where uploaded files are stored

### PostgreSQL (For Larger Deployments)

```bash
JOB_REPLAY_KEY="<your key>" ./mahresources \
  -db-type=POSTGRES \
  -db-dsn="host=localhost user=mah password=secret dbname=mahresources" \
  -file-save-path=/var/lib/mahresources/files \
  -bind-address=:8181
```

PostgreSQL also needs `JOB_REPLAY_KEY`, the key that seals background Job
input. Generate it once with `openssl rand -base64 32`, keep it with your
database credentials, and set the same value on every start; startup refuses
without it. See [Job Replay Key](../configuration/advanced.md#job-replay-key).

## Environment Variables

All flags can also be set as environment variables in a `.env` file:

```bash
# .env file
DB_TYPE=SQLITE
DB_DSN=./mahresources.db
FILE_SAVE_PATH=./files
BIND_ADDRESS=:8181
```

Then run:
```bash
./mahresources
```

## Next Steps

Next: [First Steps](./first-steps) to learn how to organize content.
