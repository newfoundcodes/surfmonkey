#!/usr/bin/env python3
"""A small site for trying the recipes on without touching a real one.

    python3 examples/fixture/server.py            # http://127.0.0.1:8099
    python3 examples/fixture/server.py --tls      # https://127.0.0.1:8099, self-signed
    surfmonkey serve --profile development        # lets the browser open localhost

It has what the recipes need: a login, a feed that loads more posts as you scroll,
a page rendered by JavaScript, a form, a price that changes, a file to download,
a page full of trackers and two versions of one page. Standard library only.
"""
import argparse
import html
import json
import os
import ssl
import subprocess
import tempfile
import threading
import time
import urllib.parse
from http import HTTPStatus
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

SESSION_COOKIE = "sid=demo-session"
FEED_PAGES = 5
FEED_PAGE_SIZE = 10

state = {"price": 100}
lock = threading.Lock()

STYLE = """
body { font: 16px/1.5 system-ui, sans-serif; margin: 0; color: #1d2433; background: #fff; }
header { background: #1f3a5f; color: #fff; padding: 12px 24px; }
header a { color: #fff; margin-right: 16px; text-decoration: none; }
main { max-width: 760px; margin: 24px auto; padding: 0 24px; }
.card { border: 1px solid #d5dbe6; border-radius: 8px; padding: 12px 16px; margin: 12px 0; }
.price { font-weight: 700; }
.error { color: #b00020; }
@media (prefers-color-scheme: dark) {
  body { background: #10141c; color: #e6e9ef; }
  .card { border-color: #2c3547; }
  a { color: #8ab4f8; }
  input, select, textarea { background: #1b2230; color: inherit; border: 1px solid #2c3547; }
}
label { display: block; margin: 8px 0; }
input, select, textarea, button { font: inherit; padding: 6px 8px; }
"""


def page(title, body, head="", theme="#1f3a5f"):
    return f"""<!doctype html>
<html lang="en"><head><meta charset="utf-8"><title>{html.escape(title)}</title>
<meta name="viewport" content="width=device-width, initial-scale=1">
<style>{STYLE}header{{background:{theme}}}</style>{head}</head>
<body><header><a href="/">Fixture</a><a href="/products">Products</a><a href="/article">Article</a><a href="/feed">Feed</a><a href="/account">Account</a></header>
<main>{body}</main></body></html>"""


def index():
    return page("Surfmonkey fixture", """
<h1>Surfmonkey fixture</h1>
<p>A site made to be captured, scraped and driven by the recipes in <code>examples/</code>.</p>
<p><img src="/static/logo.svg" alt="logo" width="96" height="96"></p>
<ul>
<li><a href="/products">Products</a>, a list to extract records from</li>
<li><a href="/login">Login</a> and <a href="/account">account</a>, behind a cookie</li>
<li><a href="/feed">Feed</a>, which loads more as you scroll</li>
<li><a href="/spa">Single page app</a>, drawn by JavaScript</li>
<li><a href="/form">Contact form</a></li>
<li><a href="/changing">A price that changes</a></li>
<li><a href="/downloads">Downloads</a></li>
<li><a href="/tracked">A page full of trackers</a></li>
<li><a href="/visual">Two versions of one page</a></li>
</ul>""")


LOGO = """<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 96 96"><rect width="96" height="96" rx="16" fill="#1f3a5f"/>
<circle cx="48" cy="44" r="22" fill="#f6c453"/><circle cx="40" cy="40" r="4" fill="#1d2433"/><circle cx="56" cy="40" r="4" fill="#1d2433"/>
<path d="M36 52q12 12 24 0" stroke="#1d2433" stroke-width="4" fill="none" stroke-linecap="round"/></svg>"""


def article():
    head = """<meta property="og:title" content="How headless browsers render pages">
<meta property="og:description" content="A short tour of what happens between a URL and a screenshot.">
<meta property="og:image" content="/static/logo.svg">
<meta name="description" content="A short tour of what happens between a URL and a screenshot.">
<meta name="author" content="Ada Lovelace">
<script type="application/ld+json">{"@context":"https://schema.org","@type":"Article","headline":"How headless browsers render pages","author":{"@type":"Person","name":"Ada Lovelace"},"datePublished":"2026-11-01"}</script>"""
    return page("How headless browsers render pages", """
<article>
<h1>How headless browsers render pages</h1>
<p><small>By <span class="author">Ada Lovelace</span>, <time datetime="2026-11-01">1 November 2026</time></small></p>
<p>A browser turns a URL into pixels in a handful of steps: it fetches the document, parses it into a tree, loads what the tree refers to, runs the scripts, works out the layout and paints.</p>
<h2>Why headless</h2>
<p>Nothing needs a window for that. A headless browser does all of it and hands the result to a program instead of a screen, which is what makes screenshots, PDFs and scraping possible on a server.</p>
<h2>What changes with scripts</h2>
<p>When a page builds itself with JavaScript, the HTML that was fetched is not the page that was painted. Waiting for the right moment, and reading the document after the scripts have run, is most of the work.</p>
<p><a href="/products">See the products</a> or <a href="https://example.org/docs">read the documentation</a>.</p>
</article>""", head=head)


PRODUCTS = [
    ("Widget", 9.99, True), ("Gadget", 24.50, True), ("Gizmo", 14.00, False), ("Doohickey", 7.25, True),
    ("Thingamajig", 31.90, True), ("Whatsit", 5.00, False), ("Contraption", 49.00, True), ("Device", 19.99, True),
    ("Sprocket", 3.75, True), ("Flange", 12.30, False), ("Bracket", 8.40, True), ("Gasket", 2.10, True),
]


def products():
    items = []
    for i, (name, price, stock) in enumerate(PRODUCTS, 1):
        items.append(
            f'<li class="product card" data-sku="SKU-{i:03d}"><a class="name" href="/products/{i}">{name} {i}</a> '
            f'<span class="price">${price:.2f}</span> <span class="stock {"in" if stock else "out"}">{"In stock" if stock else "Sold out"}</span></li>'
        )
    return page("Products", f"<h1>Products</h1><ul class='products' style='list-style:none;padding:0'>{''.join(items)}</ul>")


def login(error=""):
    note = f'<p class="error">{html.escape(error)}</p>' if error else ""
    return page("Log in", f"""<h1>Log in</h1>{note}
<form method="post" action="/login">
<label>User name <input id="username" name="username" autocomplete="username"></label>
<label>Password <input id="password" name="password" type="password" autocomplete="current-password"></label>
<button id="login" type="submit">Log in</button>
</form><p><small>The demo account is <code>demo</code> with the password <code>secret</code>.</small></p>""")


def account():
    rows = "".join(
        f'<tr class="order"><td class="id">A-{1000 + i}</td><td class="total">${t:.2f}</td><td class="status">{s}</td></tr>'
        for i, (t, s) in enumerate([(59.0, "Shipped"), (120.5, "Processing"), (18.25, "Delivered")], 1)
    )
    return page("Your account", f"""<h1>Welcome back, demo</h1>
<table id="orders"><thead><tr><th>Order</th><th>Total</th><th>Status</th></tr></thead><tbody>{rows}</tbody></table>
<script>localStorage.setItem('theme', 'dark'); localStorage.setItem('lastVisit', 'fixture');</script>""")


def feed():
    return page("Feed", f"""<h1>Feed</h1><div id="posts"></div>
<p id="status">Loading…</p><div id="sentinel" style="height:1px"></div>
<script>
let next = 1;
let busy = false;
async function more() {{
  if (busy || next === null) return;
  busy = true;
  const res = await fetch('/api/feed?page=' + next);
  const data = await res.json();
  for (const post of data.posts) {{
    const el = document.createElement('article');
    el.className = 'post card';
    el.innerHTML = '<h2 class="title"></h2><p class="body"></p>';
    el.querySelector('.title').textContent = post.title;
    el.querySelector('.body').textContent = post.body;
    document.getElementById('posts').appendChild(el);
  }}
  next = data.next;
  document.getElementById('status').textContent = next === null ? 'No more posts' : 'Scroll for more';
  if (next === null) document.getElementById('status').id = 'end';
  busy = false;
}}
new IntersectionObserver((entries) => {{ if (entries.some((e) => e.isIntersecting)) more(); }}).observe(document.getElementById('sentinel'));
more();
</script>""")


def feed_page(n):
    posts = []
    for i in range((n - 1) * FEED_PAGE_SIZE + 1, n * FEED_PAGE_SIZE + 1):
        posts.append({"id": i, "title": f"Post {i}", "body": f"The body of post number {i}."})
    return {"posts": posts, "next": n + 1 if n < FEED_PAGES else None}


def spa():
    return page("Single page app", """<div id="app"><p>Loading…</p></div>
<script>
setTimeout(async () => {
  const data = await (await fetch('/api/data')).json();
  document.getElementById('app').innerHTML =
    '<h1 id="title"></h1><ul id="list"></ul><p id="ready">ready</p>';
  document.getElementById('title').textContent = data.title;
  for (const item of data.items) {
    const li = document.createElement('li');
    li.className = 'item';
    li.textContent = item;
    document.getElementById('list').appendChild(li);
  }
}, 500);
</script>""")


def form(thanks=None):
    if thanks is not None:
        rows = "".join(f"<li><b>{html.escape(k)}</b>: {html.escape(v)}</li>" for k, v in thanks.items())
        return page("Thanks", f'<h1 id="thanks">Thanks, {html.escape(thanks.get("name", ""))}</h1><ul id="received">{rows}</ul>')
    return page("Contact", """<h1>Contact us</h1>
<form id="contact" method="post" action="/form">
<label>Name <input id="name" name="name"></label>
<label>Email <input id="email" name="email" type="email"></label>
<label>Topic <select id="topic" name="topic"><option value="sales">Sales</option><option value="support">Support</option><option value="other">Other</option></select></label>
<fieldset><legend>Plan</legend><label><input type="radio" name="plan" value="free" checked> Free</label><label><input type="radio" name="plan" value="pro"> Pro</label></fieldset>
<label><input id="newsletter" name="newsletter" type="checkbox" value="yes"> Send me the newsletter</label>
<label>Message <textarea id="message" name="message" rows="4"></textarea></label>
<button id="send" type="submit">Send</button>
</form>""")


def changing():
    with lock:
        price = state["price"]
    return page("A price that changes", f"""<h1>Gold bar</h1>
<p>Price: <span id="price" class="price">${price}.00</span></p>
<p><small>Page rendered at <span id="clock">{time.strftime('%H:%M:%S')}</span>, which changes on every visit and is no reason to report a change.</small></p>""")


def downloads():
    return page("Downloads", """<h1>Downloads</h1>
<p><a id="csv" href="/files/report.csv" download>Download the report (CSV)</a></p>
<p><button id="generate" onclick="const a=document.createElement('a'); a.href='/files/report.csv'; a.download='generated.csv'; a.click();">Generate a report</button></p>""")


def tracked():
    return page("Trackers", """<h1>A page full of trackers</h1>
<p>The content is small. Most of what the browser loads is not for the reader.</p>
<img src="/ads/banner.png" alt="ad" width="468" height="60">
<img src="/track.gif?id=1" alt="" width="1" height="1">
<script src="/ads/ad.js"></script>
<script src="/ads/analytics.js"></script>""")


def visual(version):
    if version == "2":
        theme, headline, price = "#8a1c1c", "Spring sale: 30% off", "$69.00"
    else:
        theme, headline, price = "#1f3a5f", "Spring sale: 20% off", "$79.00"
    return page("Landing page", f"""<h1>{headline}</h1>
<div class="card"><p>Everything in the shop, for a limited time.</p><p class="price">Now {price}</p><button>Buy now</button></div>""", theme=theme)


CSV = "id,name,total\n1,Ada,59.00\n2,Grace,120.50\n3,Edsger,18.25\n"
PNG = bytes.fromhex(
    "89504e470d0a1a0a0000000d49484452000000010000000108060000001f15c4890000000d49444154789c6360000002000001e221bc330000000049454e44ae426082"
)


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"
    server_version = "fixture"

    def log_message(self, *args):  # quiet
        pass

    def send(self, status, body, content_type="text/html; charset=utf-8", headers=None):
        data = body if isinstance(body, bytes) else body.encode()
        self.send_response(status)
        self.send_header("Content-Type", content_type)
        self.send_header("Content-Length", str(len(data)))
        self.send_header("Cache-Control", "no-store")
        for k, v in (headers or {}).items():
            self.send_header(k, v)
        self.end_headers()
        self.wfile.write(data)

    def redirect(self, location, headers=None):
        self.send(HTTPStatus.SEE_OTHER, "", headers={"Location": location, **(headers or {})})

    def logged_in(self):
        return SESSION_COOKIE in (self.headers.get("Cookie") or "")

    def do_GET(self):
        url = urllib.parse.urlparse(self.path)
        query = urllib.parse.parse_qs(url.query)
        route = url.path.rstrip("/") or "/"
        if route == "/":
            return self.send(200, index())
        if route == "/health":
            return self.send(200, "ok", "text/plain")
        if route == "/static/logo.svg":
            return self.send(200, LOGO, "image/svg+xml")
        if route == "/article":
            return self.send(200, article())
        if route == "/products":
            return self.send(200, products())
        if route.startswith("/products/"):
            return self.send(200, page("Product", f"<h1>Product {html.escape(route.rsplit('/', 1)[1])}</h1><p>Details.</p>"))
        if route == "/login":
            return self.send(200, login())
        if route == "/account":
            return self.send(200, account()) if self.logged_in() else self.redirect("/login")
        if route == "/logout":
            return self.redirect("/login", {"Set-Cookie": "sid=; Path=/; Max-Age=0"})
        if route == "/feed":
            return self.send(200, feed())
        if route == "/api/feed":
            n = int(query.get("page", ["1"])[0])
            if not 1 <= n <= FEED_PAGES:
                return self.send(404, json.dumps({"error": "no such page"}), "application/json")
            time.sleep(0.15)
            return self.send(200, json.dumps(feed_page(n)), "application/json")
        if route == "/spa":
            return self.send(200, spa())
        if route == "/api/data":
            return self.send(200, json.dumps({"title": "Rendered by JavaScript", "items": ["alpha", "beta", "gamma"]}), "application/json")
        if route == "/form":
            return self.send(200, form())
        if route == "/changing":
            return self.send(200, changing())
        if route == "/changing/bump":
            with lock:
                state["price"] += 5
            return self.send(200, json.dumps(state), "application/json")
        if route == "/changing/reset":
            with lock:
                state["price"] = 100
            return self.send(200, json.dumps(state), "application/json")
        if route == "/downloads":
            return self.send(200, downloads())
        if route == "/files/report.csv":
            return self.send(200, CSV, "text/csv", {"Content-Disposition": 'attachment; filename="report.csv"'})
        if route == "/tracked":
            return self.send(200, tracked())
        if route == "/ads/banner.png":
            time.sleep(0.3)
            return self.send(200, PNG, "image/png")
        if route == "/ads/ad.js":
            time.sleep(0.3)
            return self.send(200, "window.__ad = true;", "application/javascript")
        if route == "/ads/analytics.js":
            time.sleep(0.3)
            return self.send(200, "window.__analytics = true;", "application/javascript")
        if route == "/track.gif":
            time.sleep(0.2)
            return self.send(200, PNG, "image/png")
        if route == "/visual":
            return self.send(200, visual(query.get("v", ["1"])[0]))
        if route == "/slow":
            # Holds the connection, for the tests of timeouts: /slow?seconds=30 (at most two minutes).
            try:
                seconds = float(query.get("seconds", ["30"])[0])
            except ValueError:
                seconds = 30.0
            time.sleep(max(0.0, min(seconds, 120.0)))
            return self.send(200, page("Slow", "<h1>Slow</h1>"))
        if route.startswith("/status/"):
            # Answers with the status in the path, for the tests of how a page that fails is reported.
            code = route.rsplit("/", 1)[1]
            if code.isdigit() and 200 <= int(code) <= 599:
                body = "" if int(code) in (204, 205, 304) else page(f"Status {code}", f"<h1>Status {code}</h1>")
                return self.send(int(code), body)
        return self.send(404, page("Not found", "<h1>Not found</h1>"))

    def do_POST(self):
        length = int(self.headers.get("Content-Length") or 0)
        form_data = {k: v[0] for k, v in urllib.parse.parse_qs(self.rfile.read(length).decode()).items()}
        route = urllib.parse.urlparse(self.path).path.rstrip("/")
        if route == "/login":
            if form_data.get("username") == "demo" and form_data.get("password") == "secret":
                return self.redirect("/account", {"Set-Cookie": SESSION_COOKIE + "; Path=/; HttpOnly"})
            return self.send(401, login("Wrong user name or password."))
        if route == "/form":
            return self.send(200, form(form_data))
        return self.send(404, page("Not found", "<h1>Not found</h1>"))


def self_signed_context():
    """An SSL context with a certificate made for the occasion: a fixture is not a place to keep a key."""
    folder = tempfile.mkdtemp(prefix="surfmonkey-fixture-")
    cert, key = os.path.join(folder, "cert.pem"), os.path.join(folder, "key.pem")
    names = "DNS:localhost,DNS:example.com,DNS:*.example.com,DNS:example.org,DNS:*.example.org,IP:127.0.0.1"
    subprocess.run(
        ["openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-keyout", key, "-out", cert,
         "-days", "2", "-subj", "/CN=example.com", "-addext", "subjectAltName=" + names],
        check=True, capture_output=True,
    )
    context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    context.load_cert_chain(cert, key)
    for name in (cert, key):
        os.remove(name)
    os.rmdir(folder)
    return context


def main():
    parser = argparse.ArgumentParser(description=__doc__.split("\n")[0])
    parser.add_argument("--host", default="127.0.0.1")
    parser.add_argument("--port", type=int, default=8099)
    parser.add_argument("--tls", action="store_true", help="serve HTTPS with a self-signed certificate (needs openssl)")
    args = parser.parse_args()
    server = ThreadingHTTPServer((args.host, args.port), Handler)
    scheme = "http"
    if args.tls:
        server.socket = self_signed_context().wrap_socket(server.socket, server_side=True)
        scheme = "https"
    print(f"fixture site on {scheme}://{args.host}:{args.port}", flush=True)
    try:
        server.serve_forever()
    except KeyboardInterrupt:
        pass


if __name__ == "__main__":
    main()
