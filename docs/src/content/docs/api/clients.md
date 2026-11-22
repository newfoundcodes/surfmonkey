---
title: Client examples
description: Calling Surfmonkey from the shell, JavaScript, Python, Go, PHP, Ruby, Java and C# — including binary handling, errors and streaming.
sidebar:
  order: 6
keywords: [client, sdk, examples, javascript, python, go, php, ruby, java, csharp, curl]
---

Surfmonkey has no official SDKs by design: the API is plain JSON over HTTP and the [OpenAPI document](/api/openapi/) generates typed clients for every language. The snippets below use standard libraries so they work without dependencies. Replace `KEY` with an API key or drop the header when none is configured. If you would rather click than code, the [Postman, Insomnia and Bruno collections](/api/collections/) hold every request, and for a script that has no server to call, `surfmonkey extract`, `content`, `har`, `shot` and `pdf` run the one-shot operations [from the command line](/reference/cli/#extract-content-and-har).

## curl

```sh
BASE=http://localhost:9876; KEY=sk_…
curl -sf -H "X-API-Key: $KEY" "$BASE/api/v1/screenshot?url=https://example.com&fullPage=true" -o shot.png
curl -sf -H "X-API-Key: $KEY" -H 'Content-Type: application/json' "$BASE/api/v1/pdf" \
  -d '{"url":"https://example.com","format":"A4"}' -o out.pdf
curl -s  -H "X-API-Key: $KEY" -H 'Content-Type: application/json' "$BASE/api/v1/metadata" \
  -d '{"url":"https://example.com"}' | jq .data.title
```

`-f` makes curl exit non-zero on 4xx/5xx; drop it and parse the problem document when you need the error code.

## JavaScript / TypeScript

```ts
const BASE = 'http://localhost:9876';
const headers = { 'Content-Type': 'application/json', 'X-API-Key': process.env.SURFMONKEY_KEY! };

async function call<T>(path: string, body: unknown): Promise<T> {
  const res = await fetch(BASE + path, { method: 'POST', headers, body: JSON.stringify(body) });
  if (!res.ok) {
    const problem = await res.json();
    throw Object.assign(new Error(`${problem.code}: ${problem.detail}`), { problem });
  }
  return (res.headers.get('content-type') ?? '').startsWith('application/json') ? res.json() : (res.arrayBuffer() as Promise<T>);
}

const png = await call<ArrayBuffer>('/api/v1/screenshot', { url: 'https://example.com', fullPage: true });
await Bun.write('shot.png', png); // or fs.writeFileSync('shot.png', Buffer.from(png))

const { data } = await call<{ data: { title: string } }>('/api/v1/metadata', { url: 'https://example.com' });
console.log(data.title);

// session + SSE
const { session, page } = await call<any>('/api/v1/sessions', { url: 'https://example.com', ttl: 60000 });
const es = new EventSource(`${BASE}/api/v1/sessions/${session.id}/pages/${page.id}/events?types=console`);
es.onmessage = (e) => console.log(e.data);
```

## Python

```python
import base64, json, requests

BASE = "http://localhost:9876"
S = requests.Session()
S.headers.update({"X-API-Key": "sk_…"})

def call(path, **body):
    r = S.post(BASE + path, json=body, timeout=120)
    if r.status_code >= 400:
        problem = r.json()
        raise RuntimeError(f"{problem['code']} ({problem['status']}): {problem['detail']} [{problem['requestId']}]")
    return r

open("shot.png", "wb").write(call("/api/v1/screenshot", url="https://example.com", fullPage=True).content)

env = call("/api/v1/screenshot", url="https://example.com", encoding="json").json()
print(env["width"], env["height"], env["navigation"]["status"])
png = base64.b64decode(env["data"])

items = call("/api/v1/extract", url="https://news.ycombinator.com", root=".athing",
             fields=[{"name": "title", "selector": ".titleline a"}], limit=5).json()["items"]
print([i["title"] for i in items])

# async job
job = call("/api/v1/jobs", type="pdf", request={"url": "https://example.com", "format": "A4"}).json()
while job["status"] in ("queued", "running"):
    job = S.get(f"{BASE}/api/v1/jobs/{job['id']}").json()
open("out.pdf", "wb").write(S.get(f"{BASE}/api/v1/jobs/{job['id']}/result").content)
```

## Go

```go
package main

import (
    "bytes"
    "encoding/json"
    "fmt"
    "io"
    "net/http"
    "os"
)

type problem struct {
    Code, Detail, RequestID string
    Status                  int
}

func call(path string, body any) (*http.Response, error) {
    b, _ := json.Marshal(body)
    req, _ := http.NewRequest(http.MethodPost, "http://localhost:9876"+path, bytes.NewReader(b))
    req.Header.Set("Content-Type", "application/json")
    req.Header.Set("X-API-Key", os.Getenv("SURFMONKEY_KEY"))
    res, err := http.DefaultClient.Do(req)
    if err != nil {
        return nil, err
    }
    if res.StatusCode >= 400 {
        defer res.Body.Close()
        var p problem
        _ = json.NewDecoder(res.Body).Decode(&p)
        return nil, fmt.Errorf("%s (%d): %s [%s]", p.Code, p.Status, p.Detail, p.RequestID)
    }
    return res, nil
}

func main() {
    res, err := call("/api/v1/screenshot", map[string]any{"url": "https://example.com", "device": "iPhone 14 Pro"})
    if err != nil {
        panic(err)
    }
    defer res.Body.Close()
    f, _ := os.Create("phone.png")
    defer f.Close()
    io.Copy(f, res.Body)
    fmt.Println("status", res.Header.Get("X-Surfmonkey-Status"), "size", res.Header.Get("X-Surfmonkey-Width")+"x"+res.Header.Get("X-Surfmonkey-Height"))
}
```

## PHP

```php
<?php
function surfmonkey(string $path, array $body): array|string {
    $ch = curl_init("http://localhost:9876$path");
    curl_setopt_array($ch, [
        CURLOPT_POST => true,
        CURLOPT_POSTFIELDS => json_encode($body),
        CURLOPT_HTTPHEADER => ['Content-Type: application/json', 'X-API-Key: ' . getenv('SURFMONKEY_KEY')],
        CURLOPT_RETURNTRANSFER => true,
    ]);
    $out = curl_exec($ch);
    $status = curl_getinfo($ch, CURLINFO_RESPONSE_CODE);
    $type = curl_getinfo($ch, CURLINFO_CONTENT_TYPE);
    curl_close($ch);
    if ($status >= 400) {
        $p = json_decode($out, true);
        throw new RuntimeException("{$p['code']}: {$p['detail']} [{$p['requestId']}]");
    }
    return str_starts_with($type, 'application/json') ? json_decode($out, true) : $out;
}

file_put_contents('out.pdf', surfmonkey('/api/v1/pdf', ['url' => 'https://example.com', 'format' => 'A4']));
echo surfmonkey('/api/v1/metadata', ['url' => 'https://example.com'])['data']['title'], PHP_EOL;
```

## Ruby

```ruby
require "net/http"; require "json"

def surfmonkey(path, body)
  uri = URI("http://localhost:9876#{path}")
  req = Net::HTTP::Post.new(uri, "Content-Type" => "application/json", "X-API-Key" => ENV.fetch("SURFMONKEY_KEY", ""))
  req.body = body.to_json
  res = Net::HTTP.start(uri.host, uri.port, read_timeout: 120) { |http| http.request(req) }
  if res.code.to_i >= 400
    p = JSON.parse(res.body)
    raise "#{p["code"]}: #{p["detail"]} [#{p["requestId"]}]"
  end
  res["content-type"].start_with?("application/json") ? JSON.parse(res.body) : res.body
end

File.binwrite("shot.png", surfmonkey("/api/v1/screenshot", url: "https://example.com", fullPage: true))
puts surfmonkey("/api/v1/text", url: "https://example.com")["content"]
```

## Java

```java
var client = HttpClient.newHttpClient();
var body = """
  {"url":"https://example.com","format":"A4","printBackground":true}
  """;
var req = HttpRequest.newBuilder(URI.create("http://localhost:9876/api/v1/pdf"))
    .header("Content-Type", "application/json")
    .header("X-API-Key", System.getenv("SURFMONKEY_KEY"))
    .POST(HttpRequest.BodyPublishers.ofString(body))
    .build();
var res = client.send(req, HttpResponse.BodyHandlers.ofByteArray());
if (res.statusCode() >= 400) {
    throw new RuntimeException(new String(res.body(), StandardCharsets.UTF_8)); // problem+json
}
Files.write(Path.of("out.pdf"), res.body());
```

## C# (.NET)

```csharp
using var http = new HttpClient { BaseAddress = new Uri("http://localhost:9876") };
http.DefaultRequestHeaders.Add("X-API-Key", Environment.GetEnvironmentVariable("SURFMONKEY_KEY"));

var res = await http.PostAsJsonAsync("/api/v1/screenshot", new { url = "https://example.com", fullPage = true, format = "jpeg", quality = 80 });
if (!res.IsSuccessStatusCode)
{
    var problem = await res.Content.ReadFromJsonAsync<JsonElement>();
    throw new Exception($"{problem.GetProperty("code")}: {problem.GetProperty("detail")}");
}
await File.WriteAllBytesAsync("shot.jpg", await res.Content.ReadAsByteArrayAsync());
```

## Tips for every language

- Set client timeouts above the `timeout` you send (plus `security.queueTimeout`), otherwise the client gives up while the server is still working.
- Reuse connections; the server supports keep-alive and HTTP/1.1 pipelining-free concurrency up to your slot count.
- Send an `X-Request-ID` of your own to correlate client and server logs.
- Prefer `encoding: "json"` when you need dimensions and navigation details with an image; prefer binary for the smallest payload.
- Use the generated types from the OpenAPI document for request bodies — unknown fields are rejected, so typos surface at compile time instead of as `400`s.
