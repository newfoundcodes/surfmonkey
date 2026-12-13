---
title: Downloads and uploads
description: Let pages download files to the server, fetch and delete them, and upload files into file inputs.
sidebar:
  order: 18
keywords: [downloads, file download, upload, file input, attachments]
---

## Downloads

Downloads are enabled per session (`acceptDownloads`, default true). Files land in a per-session directory under `browser.downloadDir` (a temporary directory by default) and are removed when the session closes.

```sh
P=localhost:9876/api/v1/sessions/$SID/pages/$PID
curl -X POST $P/click -H 'Content-Type: application/json' -d '{"selector":"a.export-csv"}'
curl -X POST $P/wait -H 'Content-Type: application/json' -d '{"function":"true","delayMs":500}'
curl -s $P/downloads | jq .
```

```json
{
  "downloads": [
    {
      "guid": "4e1c…",
      "url": "https://shop.example.com/export.csv",
      "suggestedFilename": "orders-2026-11.csv",
      "path": "/var/lib/surfmonkey/downloads/s_8f1c/4e1c…",
      "state": "completed",
      "totalBytes": 48213,
      "receivedBytes": 48213,
      "startedAt": "…",
      "finishedAt": "…"
    }
  ]
}
```

```sh
curl -s $P/downloads/4e1c… | jq .state            # inProgress → completed | canceled
curl -o orders.csv $P/downloads/4e1c…/file        # served with Content-Disposition: attachment
curl -X DELETE $P/downloads/4e1c…
```

- The `download` SSE event fires when a download starts and when it finishes, so you can stream `…/events?types=download` instead of polling.
- Files larger than `limits.maxDownloadBytes` (256 MiB) cannot be fetched through the API (`413 download_too_large`).
- Downloads initiated by one-shot requests are discarded with the ephemeral session; use a session when you need the file.
- Fetching the file requires the same API key as the page; downloaded files are never served from a public URL.

## Uploads

```sh
curl -X POST $P/upload -H 'Content-Type: application/json' -d '{
  "selector": "input[type=file]#attachments",
  "files": [
    { "name": "photo.jpg", "contentType": "image/jpeg", "contentBase64": "/9j/4AAQSkZJRg…" },
    { "name": "notes.txt", "contentType": "text/plain", "contentBase64": "SGVsbG8sIHdvcmxkIQ==" }
  ]
}'
```

Files are decoded, written to a temporary location and attached to the input element; the page sees a normal `change` event and `input.files`. Multiple files require a `multiple` input. Limits: `limits.maxUploadBytes` (32 MiB) per request and the HTTP body limit. The same parameters work as the `upload` [automation step](/guides/automation/).

Pages that open a file chooser through a button rather than a visible input still have an `<input type=file>` somewhere in the DOM — find it with `GET …/dom/forms` or `POST …/dom/query` and target it directly.
