package main

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// A list of products with a second list on the page that has the same kind of
// item, one product without a price and one without tags.
const shopPage = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><title>Shop</title>
<style>body{font:16px sans-serif} li{display:block;margin:6px;padding:6px;border:1px solid #ccc}</style></head>
<body>
<main>
<h1>Shop</h1>
<ul class="products">
  <li class="product"><a class="thumb" href="/p/anvil"><img src="/img/anvil.png" alt="Anvil"></a><h3 class="title">Anvil</h3><p class="price">$10.00</p><span class="tag">heavy</span><span class="tag">iron</span><a class="buy" href="/buy/anvil">Buy</a></li>
  <li class="product"><a class="thumb" href="/p/rope"><img src="/img/rope.png" alt="Rope"></a><h3 class="title">Rope</h3><p class="price">$4.50</p><span class="tag">long</span><a class="buy" href="/buy/rope">Buy</a></li>
  <li class="product"><a class="thumb" href="/p/bucket"><img src="/img/bucket.png" alt="Bucket"></a><h3 class="title">Bucket</h3><a class="buy" href="/buy/bucket">Buy</a></li>
</ul>
<aside><h2>Featured</h2>
<ul class="featured">
  <li class="product"><h3 class="title">Magnet</h3><p class="price">$2.00</p></li>
  <li class="product"><h3 class="title">Chain</h3><p class="price">$7.25</p></li>
</ul></aside>
</main></body></html>`

func TestPickingAList(t *testing.T) {
	h := browserHarness(t)
	page := h.page("shop", shopPage)

	st := h.runPicker(t, page, `
		pick(".products li:nth-child(1) h3");
		return state();`)
	if st.Mode != "field" || st.Single {
		t.Errorf("mode = %q, single = %v", st.Mode, st.Single)
	}
	// The items of the list that was clicked are the first choice, the ones
	// that look like them everywhere on the page the second.
	if st.Root != "ul.products > li.product" || st.Items != 3 {
		t.Errorf("root = %q for %d items", st.Root, st.Items)
	}
	if len(st.Choices) < 2 || st.Choices[0].Kind != "list" || st.Choices[0].Count != 3 || st.Choices[1].Selector != "li.product" || st.Choices[1].Kind != "page" || st.Choices[1].Count != 5 {
		t.Errorf("choices = %s", describe(st.Choices))
	}
	if len(st.Fields) != 1 || st.Fields[0].Name != "title" || st.Fields[0].Selector != "h3.title" || st.Fields[0].Hits != 3 || st.Fields[0].Total != 3 {
		t.Errorf("fields = %s", describe(st.Fields))
	}
	ext := h.verify(t, st)
	if ext.Total != 3 || ext.Items[0]["title"] != "Anvil" || ext.Items[2]["title"] != "Bucket" {
		t.Errorf("items = %v", ext.Items)
	}
	if st.Request["waitForSelector"] != "ul.products > li.product" || st.Request["url"] != page {
		t.Errorf("request = %v", st.Request)
	}
}

func TestPickingValues(t *testing.T) {
	h := browserHarness(t)
	page := h.page("shop", shopPage)

	st := h.runPicker(t, page, `
		pick(".products li:nth-child(1) h3");
		pick(".products li:nth-child(1) .price");
		pick(".products li:nth-child(1) .buy");
		pick(".products li:nth-child(1) .buy");
		pick(".products li:nth-child(1) img");
		pick(".products li:nth-child(1) img");
		pick(".products li:nth-child(1) .tag");
		var tags = box("tag");
		var all = tags.querySelector("input[type=checkbox]");
		var before = ui(".field .cov.bad") ? ui(".field .cov.bad").textContent : "";
		all.checked = true;
		all.dispatchEvent(new Event("change", { bubbles: true }));
		return state(before);`)
	got := map[string]pickedField{}
	for _, f := range st.Fields {
		got[f.Name] = f
	}
	for name, want := range map[string][2]string{
		"title":     {"h3.title", ""},
		"price":     {"p.price", ""},
		"buy":       {"a.buy", ""},
		"url":       {"a.buy", "href"},
		"image":     {"img", "src"},
		"image_url": {"a.thumb", "href"},
		"tag":       {"span.tag", ""},
	} {
		f, ok := got[name]
		if !ok {
			t.Errorf("no value named %q among %v", name, fieldNames(st))
			continue
		}
		if f.Selector != want[0] || f.Attribute != want[1] {
			t.Errorf("%s reads %q @ %q, want %q @ %q", name, f.Selector, f.Attribute, want[0], want[1])
		}
	}
	if len(st.Fields) != 7 {
		t.Errorf("%d values: %v", len(st.Fields), fieldNames(st))
	}
	if tag := got["tag"]; !tag.Multiple || tag.List == nil || tag.List.Count != 2 {
		t.Errorf("tag = %+v", tag)
	}
	// The product without a price is said to be one of three.
	if price := got["price"]; price.Hits != 2 || price.Total != 3 {
		t.Errorf("price is in %d of %d items", price.Hits, price.Total)
	}
	if st.Extra != "in 2 of 3 items" {
		t.Errorf("the coverage that is flagged says %q", st.Extra)
	}

	ext := h.verify(t, st)
	b := h.base
	want := []map[string]any{
		{"title": "Anvil", "price": "$10.00", "buy": "Buy", "url": b + "/buy/anvil", "image": b + "/img/anvil.png", "image_url": b + "/p/anvil", "tag": []any{"heavy", "iron"}},
		{"title": "Rope", "price": "$4.50", "buy": "Buy", "url": b + "/buy/rope", "image": b + "/img/rope.png", "image_url": b + "/p/rope", "tag": []any{"long"}},
		{"title": "Bucket", "price": nil, "buy": "Buy", "url": b + "/buy/bucket", "image": b + "/img/bucket.png", "image_url": b + "/p/bucket", "tag": []any{}},
	}
	if !reflect.DeepEqual(ext.Items, toAny(want)) {
		t.Errorf("the API gives\n%s\nwant\n%s", describe(ext.Items), describe(want))
	}
	// The request is the minimum: what was left at its default is not in it.
	for _, f := range requestFields(t, st) {
		if f["name"] == "title" && len(f) != 2 {
			t.Errorf("title is sent as %v", f)
		}
	}
}

func toAny(items []map[string]any) []map[string]interface{} {
	return items
}

func TestPickingAPageOfOneItem(t *testing.T) {
	h := browserHarness(t)
	page := h.page("detail", `<!doctype html><html><head><meta charset="utf-8"><title>Anvil</title></head><body>
<nav><a href="/">Home</a></nav>
<article>
  <h1 class="product-title">Anvil</h1>
  <p class="price">$10.00</p>
  <a class="buy" href="/buy/anvil">Buy now</a>
</article>
<footer><p>Contact</p></footer>
</body></html>`)

	st := h.runPicker(t, page, `
		pick("h1");
		pick(".price");
		pick(".buy");
		pick(".buy");
		return state();`)
	if !st.Single || st.Root != "" || st.Items != 1 {
		t.Errorf("single = %v, root = %q, items = %d", st.Single, st.Root, st.Items)
	}
	if _, has := st.Request["root"]; has {
		t.Errorf("the request names a root: %v", st.Request)
	}
	if _, has := st.Request["waitForSelector"]; has {
		t.Errorf("the request waits for a root that it does not have: %v", st.Request)
	}
	if len(st.Fields) != 4 {
		t.Fatalf("values = %v", fieldNames(st))
	}
	ext := h.verify(t, st)
	want := map[string]any{"title": "Anvil", "price": "$10.00", "buy": "Buy now", "url": h.base + "/buy/anvil"}
	if ext.Total != 1 || !reflect.DeepEqual(ext.Items[0], want) {
		t.Errorf("items = %s", describe(ext.Items))
	}
}

func TestOnePageWhereThingsRepeat(t *testing.T) {
	h := browserHarness(t)
	page := h.page("shop", shopPage)
	// "The page is one item" on a page where the items could have been found:
	// the first title is the one, wherever it is.
	st := h.runPicker(t, page, `
		pressText("The page is one item");
		pick(".products li:nth-child(1) h3");
		return state();`)
	if !st.Single || st.Items != 1 || len(st.Fields) != 1 {
		t.Fatalf("single = %v, items = %d, values = %v", st.Single, st.Items, fieldNames(st))
	}
	ext := h.verify(t, st)
	if ext.Total != 1 || ext.Items[0]["title"] != "Anvil" {
		t.Errorf("items = %s", describe(ext.Items))
	}
}

func TestChoosingTheItemsOfTheWholePage(t *testing.T) {
	h := browserHarness(t)
	page := h.page("shop", shopPage)
	st := h.runPicker(t, page, `
		pick(".featured li:nth-child(1) h3");
		pick(".featured li:nth-child(1) .price");
		var first = state();
		choose("select[aria-label='Which items']", "1");
		return state(first);`)
	if st.Root != "li.product" || st.Items != 5 {
		t.Fatalf("root = %q, items = %d", st.Root, st.Items)
	}
	extra, _ := st.Extra.(map[string]any)
	if extra["root"] != "ul.featured > li.product" {
		t.Errorf("before the choice the root was %v", extra["root"])
	}
	ext := h.verify(t, st)
	titles := make([]string, 0, len(ext.Items))
	for _, it := range ext.Items {
		titles = append(titles, fmt.Sprint(it["title"]))
	}
	if strings.Join(titles, ",") != "Anvil,Rope,Bucket,Magnet,Chain" {
		t.Errorf("titles = %v", titles)
	}
}

// Names that a build tool made up are not what a selector is made of.
func TestGeneratedClassNamesAreNotUsed(t *testing.T) {
	h := browserHarness(t)
	for name, html := range map[string]string{
		"styled": `<div class="grid">
  <div class="css-1x2y3z"><h2 class="sc-bdfBwQ">One</h2><span class="sc-gsDKAQ kQWdzB">$5</span></div>
  <div class="css-9a8b7c"><h2 class="sc-bdfBwQ">Two</h2><span class="sc-gsDKAQ kQWdzB">$6</span></div>
  <div class="css-4d5e6f"><h2 class="sc-bdfBwQ">Three</h2><span class="sc-gsDKAQ kQWdzB">$7</span></div>
</div>`,
		"modules": `<section class="Page_list__q7Zr1">
  <article class="Card_root__1aB2c is-active"><h2 class="Card_title__x9Y8z">One</h2><b class="Card_price__x9Y8z">$5</b></article>
  <article class="Card_root__1aB2c"><h2 class="Card_title__x9Y8z">Two</h2><b class="Card_price__x9Y8z">$6</b></article>
  <article class="Card_root__1aB2c"><h2 class="Card_title__x9Y8z">Three</h2><b class="Card_price__x9Y8z">$7</b></article>
</section>`,
	} {
		t.Run(name, func(t *testing.T) {
			page := h.page(name, "<!doctype html><html><head><meta charset=\"utf-8\"></head><body>"+html+"</body></html>")
			first, second := "h2", "span, b"
			st := h.runPicker(t, page, `
				pick("`+first+`");
				pick("`+second+`");
				return state();`)
			if st.Items != 3 || len(st.Fields) != 2 {
				t.Fatalf("items = %d, values = %v\n%s", st.Items, fieldNames(st), describe(st.Request))
			}
			joined := st.Root + " " + st.Fields[0].Selector + " " + st.Fields[1].Selector
			for _, generated := range []string{"css-", "sc-", "kQWdzB", "Card_", "Page_", "is-active", "__"} {
				if strings.Contains(joined, generated) {
					t.Errorf("%q is a name that was made up, and it is in %q", generated, joined)
				}
			}
			ext := h.verify(t, st)
			if ext.Total != 3 || ext.Items[2]["title"] != "Three" && ext.Items[2]["field"] != "$7" {
				t.Errorf("items = %s", describe(ext.Items))
			}
			t.Logf("%s: %s", name, describe(st.Request))
		})
	}
}

// When what was clicked is not what repeats, Wider takes the item around it,
// and the values already picked are found from there.
func TestWiderItems(t *testing.T) {
	h := browserHarness(t)
	page := h.page("grid", `<!doctype html><html><head><meta charset="utf-8"></head><body>
<div class="table">
  <div class="row"><div><span>Anvil</span></div><div><span>10</span></div></div>
  <div class="row"><div><span>Rope</span></div><div><span>4</span></div></div>
  <div class="row"><div><span>Bucket</span></div><div><span>7</span></div></div>
</div></body></html>`)

	st := h.runPicker(t, page, `
		pick(".row:nth-child(1) div:nth-child(2) span");
		var narrow = state();
		pressText("Wider");
		return state(narrow);`)
	narrow, _ := st.Extra.(map[string]any)
	// First the cells of the row, told apart from the other rows by their place.
	if narrow["root"] != "div.row:nth-child(1) > div" {
		t.Errorf("the first item was %v", narrow["root"])
	}
	if st.Root != "div.row" || st.Items != 3 {
		t.Fatalf("root = %q for %d items, note %q", st.Root, st.Items, st.Note)
	}
	// The value was the second cell's span, and it is that from the row.
	if len(st.Fields) != 1 || st.Fields[0].Selector != ":scope > div:nth-child(2) > span:nth-child(1)" || st.Fields[0].Hits != 3 {
		t.Fatalf("values = %s", describe(st.Fields))
	}
	ext := h.verify(t, st)
	if ext.Total != 3 || ext.Items[0]["field"] != "10" || ext.Items[2]["field"] != "7" {
		t.Errorf("items = %s", describe(ext.Items))
	}
	// There is nothing wider than the rows.
	again := h.runPicker(t, page, `
		pick(".row:nth-child(1) div:nth-child(2) span");
		pressText("Wider");
		pressText("Wider");
		return state();`)
	if again.Root != "div.row" || !strings.Contains(again.Note, "nothing around these items that repeats") {
		t.Errorf("root = %q, note = %q", again.Root, again.Note)
	}
}

// A second click on a value reads where it links to, when it is a link or is in
// one.
func TestTheSecondClickReadsTheLinkAround(t *testing.T) {
	h := browserHarness(t)
	page := h.page("cards", `<!doctype html><html><head><meta charset="utf-8"></head><body>
<div class="cards">
  <div class="card"><a href="/a/1"><span class="t">First</span></a><p class="d">One</p></div>
  <div class="card"><a href="/a/2"><span class="t">Second</span></a><p class="d">Two</p></div>
  <div class="card"><span class="t">Third</span><p class="d">Three</p></div>
</div></body></html>`)
	st := h.runPicker(t, page, `
		pick(".card:nth-child(1) .t");
		pick(".card:nth-child(1) .t");
		var once = state();
		pick(".card:nth-child(1) .t");
		pick(".card:nth-child(1) .d");
		pick(".card:nth-child(1) .d");
		return state(once.fields.length);`)
	if len(st.Fields) != 3 || st.Extra != float64(2) {
		t.Fatalf("values = %v (%v after the second click)", fieldNames(st), st.Extra)
	}
	// The third click on the same value, and the second on one that is in no link.
	if !strings.Contains(st.Note, "already a value") {
		t.Errorf("note = %q", st.Note)
	}
	url := fieldNamed(t, st, "url")
	if url.Selector != "a" || url.Attribute != "href" || url.Hits != 2 || url.Total != 3 {
		t.Errorf("url = %+v", url)
	}
	ext := h.verify(t, st)
	if ext.Items[1]["url"] != h.base+"/a/2" || ext.Items[2]["url"] != nil || ext.Items[2]["t"] != "Third" && ext.Items[2]["title"] != "Third" {
		t.Errorf("items = %s", describe(ext.Items))
	}
}

func TestAttributesAndAddresses(t *testing.T) {
	h := browserHarness(t)
	page := h.page("attrs", `<!doctype html><html><head><meta charset="utf-8"><base href="/deep/"><title>Rows</title></head><body>
<ul class="rows">
  <li class="row"><input class="qty" value="3"><time datetime="2026-11-23">Nov 23</time><img class="pic" src="a.png" alt="A"><div class="blurb"><b>bold</b> text</div><a class="more" href="x/y?z=1&amp;w=2">more</a></li>
  <li class="row"><input class="qty" value="5"><time datetime="2026-11-24">Nov 24</time><img class="pic" src="b.png" alt="B"><div class="blurb"><b>two</b> words</div><a class="more" href="/abs">more</a></li>
</ul></body></html>`)
	st := h.runPicker(t, page, `
		pick(".row:nth-child(1) .qty");
		pick(".row:nth-child(1) time");
		setAttr("date", "datetime");
		pick(".row:nth-child(1) img");
		setAttr("pic", "alt");
		pick(".row:nth-child(1) .blurb");
		setAttr("blurb", "html");
		pick(".row:nth-child(1) .more");
		pick(".row:nth-child(1) .more");
		setAttr("more", "outerHTML");
		return state();`)
	attrs := map[string]string{}
	for _, f := range st.Fields {
		attrs[f.Name] = f.Attribute
	}
	want := map[string]string{"count": "value", "date": "datetime", "pic": "alt", "blurb": "html", "more": "outerHTML", "url": "href"}
	if !reflect.DeepEqual(attrs, want) {
		t.Errorf("what is read = %v, want %v", attrs, want)
	}
	ext := h.verify(t, st)
	first := ext.Items[0]
	for k, v := range map[string]string{
		"count": "3", "date": "2026-11-23", "pic": "A", "blurb": "<b>bold</b> text",
		"more": `<a class="more" href="x/y?z=1&amp;w=2">more</a>`,
		// Relative to the base of the page, as the browser reads it.
		"url": h.base + "/deep/x/y?z=1&w=2",
	} {
		if first[k] != v {
			t.Errorf("%s = %q, want %q", k, first[k], v)
		}
	}
	if ext.Items[1]["url"] != h.base+"/abs" {
		t.Errorf("url of the second = %v", ext.Items[1]["url"])
	}
}

func TestLimitWaitAndAddressOfThePage(t *testing.T) {
	h := browserHarness(t)
	page := h.page("shop", shopPage)
	st := h.runPicker(t, page, `
		pick(".products li:nth-child(1) h3");
		type("input[aria-label='Limit']", "2");
		tick("input[aria-label='Wait for the items']", false);
		type("input[aria-label='Page']", location.href + "?page=2");
		return state();`)
	if st.Request["limit"] != float64(2) || st.Request["url"] != page+"?page=2" {
		t.Errorf("request = %v", st.Request)
	}
	if _, has := st.Request["waitForSelector"]; has {
		t.Errorf("the request waits when it was told not to: %v", st.Request)
	}
	ext := h.verify(t, st)
	if ext.Total != 3 || ext.Count != 2 || len(ext.Items) != 2 {
		t.Errorf("total = %d, count = %d", ext.Total, ext.Count)
	}

	// The part of the address after # is not part of the page, and a limit that
	// is not a number is not one.
	st = h.runPicker(t, page+"#reviews", `
		pick(".products li:nth-child(1) h3");
		type("input[aria-label='Limit']", "abc");
		return state();`)
	if st.Request["url"] != page {
		t.Errorf("url = %v, want %v", st.Request["url"], page)
	}
	if _, has := st.Request["limit"]; has {
		t.Errorf("a limit that is not a number is sent: %v", st.Request)
	}
}

func TestTheCommands(t *testing.T) {
	h := browserHarness(t)
	page := h.page("shop", shopPage)
	st := h.runPicker(t, page, `
		pick(".products li:nth-child(1) h3");
		pick(".products li:nth-child(1) .buy");
		pick(".products li:nth-child(1) .buy");
		pressText("curl");
		var curl = ui("textarea.out").value;
		tick("input[aria-label='Send an API key']", true);
		type("input[aria-label='Server']", "https://sm.example.com:9876/");
		var withKey = ui("textarea.out").value;
		pressText("surfmonkey");
		var cli = ui("textarea.out").value;
		pressText("Request");
		return state({ curl: curl, withKey: withKey, cli: cli });`)
	extra := st.Extra.(map[string]any)
	body := `{"url":"` + page + `","root":"ul.products > li.product","fields":[{"name":"title","selector":"h3.title"},{"name":"buy","selector":"a.buy"},{"name":"url","selector":"a.buy","attribute":"href"}],"waitForSelector":"ul.products > li.product"}`
	wantCurl := "curl -sS -X POST 'http://localhost:9876/api/v1/extract' \\\n  -H 'Content-Type: application/json' \\\n  -d '" + body + "'"
	if extra["curl"] != wantCurl {
		t.Errorf("curl =\n%v\nwant\n%s", extra["curl"], wantCurl)
	}
	wantKey := "curl -sS -X POST 'https://sm.example.com:9876/api/v1/extract' \\\n  -H 'Content-Type: application/json' \\\n  -H \"X-API-Key: $SURFMONKEY_API_KEY\" \\\n  -d '" + body + "'"
	if extra["withKey"] != wantKey {
		t.Errorf("curl with a key =\n%v\nwant\n%s", extra["withKey"], wantKey)
	}
	wantCLI := "surfmonkey extract '" + page + "' \\\n  --root 'ul.products > li.product' \\\n  --field 'title=h3.title' \\\n  --field 'buy=a.buy' \\\n  --field 'url=a.buy@href' \\\n  --wait-for-selector 'ul.products > li.product'"
	if extra["cli"] != wantCLI {
		t.Errorf("surfmonkey =\n%v\nwant\n%s", extra["cli"], wantCLI)
	}
	// The first tab is the request itself, as JSON.
	if !strings.HasPrefix(st.Out, "{\n  \"url\": ") {
		t.Errorf("request tab = %.60q", st.Out)
	}
}

func TestManyItems(t *testing.T) {
	h := browserHarness(t)
	var b strings.Builder
	b.WriteString(`<!doctype html><html><head><meta charset="utf-8"></head><body><ol class="long">`)
	for i := 1; i <= 400; i++ {
		fmt.Fprintf(&b, `<li class="entry"><span class="n">%d</span></li>`, i)
	}
	b.WriteString(`</ol></body></html>`)
	page := h.page("long", b.String())
	st := h.runPicker(t, page, `
		pick(".entry:nth-child(7) .n");
		return state({ outlined: layer("item"), values: layer("value"), cov: box("n").querySelector(".cov").textContent, bad: !!box("n").querySelector(".cov.bad") });`)
	extra := st.Extra.(map[string]any)
	if st.Items != 400 || extra["outlined"] != float64(150) {
		t.Errorf("items = %d, outlined = %v", st.Items, extra["outlined"])
	}
	// How many have the value is said for the first ones and not flagged.
	if extra["cov"] != "in 300 of the first 300 items" || extra["bad"] != false {
		t.Errorf("coverage = %v (flagged: %v)", extra["cov"], extra["bad"])
	}
	ext := h.verify(t, st)
	if ext.Total != 400 || ext.Count != 400 {
		t.Errorf("total = %d, count = %d", ext.Total, ext.Count)
	}
}

// Whatever the markup, the selector that the picker makes for an element finds
// that element in its own item, and the API finds with it what the picker says.
func TestSelectorsOfEveryElement(t *testing.T) {
	h := browserHarness(t)
	pages := []struct {
		name  string
		html  string
		item  string
		root  string   // the root the picker offers first
		cover []string // elements that every item has, and that must be found in every item
		check func(t *testing.T, fields []shapeField)
	}{
		{
			name: "table",
			html: `<table><thead><tr><th>Name</th><th>Price</th></tr></thead><tbody>
<tr><td>Anvil</td><td><b>10</b> <i>USD</i></td><td><a href="/a">view</a></td></tr>
<tr><td>Rope</td><td><b>4</b> <i>USD</i></td><td><a href="/r">view</a></td></tr>
<tr><td>Bucket</td><td><b>7</b></td><td><a href="/b">view</a></td></tr>
</tbody></table>`,
			item:  "tbody tr:nth-child(1)",
			root:  "tbody > tr",
			cover: []string{"td:nth-child(1)", "b", "a"},
		},
		{
			name: "hooks",
			html: `<div id="results">
<article data-testid="result-card" class="Result_card__x1y2z3"><h2 data-testid="result-title">One</h2><span id="price-1" class="amount">$1</span><p class="note">a</p></article>
<article data-testid="result-card" class="Result_card__x1y2z3"><h2 data-testid="result-title">Two</h2><span id="price-2" class="amount">$2</span><p class="note">b</p></article>
<article data-testid="result-card" class="Result_card__x1y2z3"><h2 data-testid="result-title">Three</h2><span id="price-3" class="amount">$3</span><p class="note">c</p></article>
</div>`,
			item:  "article",
			root:  `[data-testid="result-card"]`,
			cover: []string{"h2", ".amount", ".note"},
			check: func(t *testing.T, fields []shapeField) {
				for _, f := range fields {
					switch f.Tag {
					case "h2":
						if f.Selector != `[data-testid="result-title"]` {
							t.Errorf("the title is found by %q, not by the hook that was made for it", f.Selector)
						}
					case "span":
						// Its id is only in one item, and only the class is in all of them.
						if f.Selector != "span.amount" {
							t.Errorf("the amount is found by %q", f.Selector)
						}
					}
				}
			},
		},
		{
			name: "special",
			html: `<ul>
<li class="item w-1/2 md:flex"><span class="a.b">one</span><em class="x--y">1</em></li>
<li class="item w-1/2 md:flex"><span class="a.b">two</span><em class="x--y">2</em></li>
<li class="item w-1/2 md:flex"><span class="a.b">three</span><em class="x--y">3</em></li>
</ul>`,
			item:  "li",
			root:  "li.item.w-1\\/2.md\\:flex",
			cover: []string{"span", "em"},
		},
		{
			name: "nested",
			html: `<ul class="tree">
<li class="node"><span class="label">A</span><ul><li class="node"><span class="label">A1</span></li><li class="node"><span class="label">A2</span></li></ul></li>
<li class="node"><span class="label">B</span><ul><li class="node"><span class="label">B1</span></li></ul></li>
<li class="node"><span class="label">C</span></li>
</ul>`,
			item: "ul.tree > li:nth-child(1)",
			root: "ul.tree > li.node",
		},
		{
			name: "forms",
			html: `<div class="line"><label>Qty</label><input name="q" value="1"><select><option>a</option><option>b</option></select><textarea>t1</textarea></div>
<div class="line"><label>Qty</label><input name="q" value="2"><select><option>c</option></select><textarea>t2</textarea></div>
<div class="line"><label>Qty</label><input name="q" value="3"><select><option>d</option></select><textarea>t3</textarea></div>`,
			item:  ".line",
			root:  "div.line",
			cover: []string{"label", "input", "select", "textarea"},
		},
		{
			name: "shifting",
			html: `<div class="row"><span class="badge">new</span><span>Anvil</span><span>10</span></div>
<div class="row"><span>Rope</span><span>4</span></div>
<div class="row"><span class="badge">sale</span><span>Bucket</span><span>7</span></div>`,
			item: ".row",
			root: "div.row",
		},
		{
			name: "same tags",
			html: `<div class="board">
<section><div><div><span>a1</span></div><div><span>a2</span></div></div></section>
<section><div><div><span>b1</span></div><div><span>b2</span></div></div></section>
<section><div><div><span>c1</span></div><div><span>c2</span></div></div></section>
</div>`,
			item: "section",
			root: "section",
		},
	}
	for _, p := range pages {
		t.Run(p.name, func(t *testing.T) {
			page := h.page("shape-"+strings.ReplaceAll(p.name, " ", "-"), "<!doctype html><html><head><meta charset=\"utf-8\"></head><body>"+p.html+"</body></html>")
			var got struct {
				Request map[string]any `json:"request"`
				Preview struct {
					Total int              `json:"total"`
					Items []map[string]any `json:"items"`
				} `json:"preview"`
				Root    string       `json:"root"`
				Items   int          `json:"items"`
				Fields  []shapeField `json:"fields"`
				Covered []struct {
					Cover    string `json:"cover"`
					Selector string `json:"selector"`
					Hits     int    `json:"hits"`
					Total    int    `json:"total"`
				} `json:"covered"`
			}
			h.script(t, page, `
				var item = $(`+jsString(p.item)+`);
				var choices = core.rootChoices(item);
				var root = choices[0].selector;
				var items = core.matches(root, document);
				var all = item.querySelectorAll("*");
				var fields = [];
				for (var i = 0; i < all.length; i++) {
				  var el = all[i];
				  var picked = core.fieldSelector(el, item, items);
				  var found = core.matches(picked.selector, item);
				  fields.push({ name: "f" + i, tag: el.localName, selector: picked.selector,
				    unique: found.length === 1 && found[0] === el, hits: picked.hits, total: picked.total });
				}
				var model = { url: location.href, root: root, limit: 0,
				  fields: fields.map(function (f) { return { name: f.name, selector: f.selector }; }) };
				var covered = `+jsList(p.cover)+`.map(function (sel) {
				  var picked = core.fieldSelector($(sel, item), item, items);
				  return { cover: sel, selector: picked.selector, hits: picked.hits, total: picked.total };
				});
				return { request: core.buildRequest(model), preview: core.preview(model, document, 100000),
				         root: root, items: items.length, fields: fields, covered: covered };`, &got)
			if got.Root != p.root {
				t.Errorf("the items are found by %q, want %q", got.Root, p.root)
			}
			if len(got.Fields) == 0 {
				t.Fatal("no elements")
			}
			for _, f := range got.Fields {
				if !f.Unique {
					t.Errorf("%s (%s) is not the only element that %q finds in its item", f.Name, f.Tag, f.Selector)
				}
			}
			for _, c := range got.Covered {
				if c.Hits != c.Total || c.Total != got.Items {
					t.Errorf("%s: %q finds it in %d of %d items (there are %d)", c.Cover, c.Selector, c.Hits, c.Total, got.Items)
				}
			}
			if p.check != nil {
				p.check(t, got.Fields)
			}
			// What the API finds with all these selectors at once.
			ext := h.extract(t, got.Request)
			if ext.Total != got.Preview.Total || len(ext.Items) != len(got.Preview.Items) {
				t.Fatalf("the API finds %d items (%d returned), the picker %d (%d)", ext.Total, len(ext.Items), got.Preview.Total, len(got.Preview.Items))
			}
			for i := range ext.Items {
				if !reflect.DeepEqual(ext.Items[i], got.Preview.Items[i]) {
					t.Errorf("item %d: the API gives %v, the picker said %v", i, ext.Items[i], got.Preview.Items[i])
				}
			}
		})
	}
}

// shapeField is a value made for one element of an item.
type shapeField struct {
	Name     string `json:"name"`
	Tag      string `json:"tag"`
	Selector string `json:"selector"`
	Unique   bool   `json:"unique"`
	Hits     int    `json:"hits"`
	Total    int    `json:"total"`
}

// jsString writes s as a JavaScript string literal.
func jsString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// jsList writes a list of strings as a JavaScript array.
func jsList(list []string) string {
	if list == nil {
		list = []string{}
	}
	b, _ := json.Marshal(list)
	return string(b)
}

func TestSuggestedNames(t *testing.T) {
	h := browserHarness(t)
	page := h.page("shop", shopPage)
	cases := []struct {
		html  string
		taken string
		want  string
	}{
		{`<span itemprop="price">1</span>`, `{}`, "price"},
		{`<div class="product-title">x</div>`, `{}`, "title"},
		{`<span class="author-name">x</span>`, `{}`, "author"},
		{`<span class="StockStatus">x</span>`, `{}`, "stock_status"},
		{`<span class="stock-status">x</span>`, `{}`, "stock_status"},
		{`<span class="sku">x</span>`, `{}`, "sku"},
		{`<p class="text-lg font-bold">x</p>`, `{}`, "text"},
		{`<span class="p-4 css-1x2y3z">x</span>`, `{}`, "field"},
		{`<div id="description">x</div>`, `{}`, "description"},
		{`<h3>x</h3>`, `{}`, "title"},
		{`<a href="/x">x</a>`, `{}`, "link"},
		{`<img src="/x.png">`, `{}`, "image"},
		{`<time>x</time>`, `{}`, "date"},
		{`<button>x</button>`, `{}`, "button"},
		{`<p>x</p>`, `{}`, "text"},
		{`<div>x</div>`, `{}`, "field"},
		{`<h3 class="title">x</h3>`, `{"title":true}`, "title_2"},
		{`<h3 class="title">x</h3>`, `{"title":true,"title_2":true}`, "title_3"},
	}
	var names []string
	h.script(t, page, `
		var cases = `+jsonOf(t, cases, func(c struct{ html, taken, want string }) any {
		return map[string]any{"html": c.html, "taken": json.RawMessage(c.taken)}
	})+`;
		return cases.map(function (c) {
		  var host = document.createElement("div");
		  host.innerHTML = c.html;
		  return core.suggestName(host.firstChild, c.taken);
		});`, &names)
	if len(names) != len(cases) {
		t.Fatalf("%d names for %d cases", len(names), len(cases))
	}
	for i, c := range cases {
		if names[i] != c.want {
			t.Errorf("%s (taken %s) is called %q, want %q", c.html, c.taken, names[i], c.want)
		}
	}
}

func jsonOf[T any](t *testing.T, list []T, f func(T) any) string {
	t.Helper()
	out := make([]any, 0, len(list))
	for _, c := range list {
		out = append(out, f(c))
	}
	b, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Class names that a person chose, and those that a build tool or a state of
// the moment gave.
func TestStableTokens(t *testing.T) {
	h := browserHarness(t)
	page := h.page("shop", shopPage)
	stable := []string{
		"product", "product-card", "card_body", "CardBody", "productCardTitle", "price", "col12", "item2", "w-1/2", "md:flex",
		"btn-primary", "SearchResult", "result__title", "a", "x--y", "h3", "gridCell", "navItem", "StockStatus", "tabPanel",
	}
	unstable := []string{
		"", "active", "is-open", "has-error", "selected", "hover", "css-1x2y3z", "sc-bdfBwQ", "jsx-3849827", "svelte-1abc2de",
		"emotion-0", "_ngcontent-abc-c12", "Card_title__3xK9Z", "kQWdzB", "bdfBwQ", "x7f3a9c2e1b4d", "123abc", "row-1234567",
		"ng-tns-c12-3", "Button_root__x9Y8z", "css-1a2b3c-Card", "astro-ABC123",
	}
	var got struct {
		Stable   []bool `json:"stable"`
		Unstable []bool `json:"unstable"`
	}
	h.script(t, page, `
		var a = `+jsList(stable)+`, b = `+jsList(unstable)+`;
		return { stable: a.map(core.stableToken), unstable: b.map(core.stableToken) };`, &got)
	for i, tok := range stable {
		if !got.Stable[i] {
			t.Errorf("%q was chosen by a person and is kept, but the picker takes it for generated", tok)
		}
	}
	for i, tok := range unstable {
		if got.Unstable[i] {
			t.Errorf("%q is generated or a state, and the picker would select by it", tok)
		}
	}
}
