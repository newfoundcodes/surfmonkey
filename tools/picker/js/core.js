/*
 * Surfmonkey element picker: the part that has no user interface.
 *
 * It turns elements of a page into the request of POST /api/v1/extract and
 * into the commands that send it. It reads the page and changes nothing in it,
 * and it does nothing when it is loaded.
 *
 * The bookmarklet and the browser extension share this file, which is why it
 * is written in plain ES5, ends every statement with a semicolon and has no
 * template literals: it has to survive being made into a javascript: URL.
 */
(function (global) {
  "use strict";

  var NS = (global.__surfmonkeyPicker = global.__surfmonkeyPicker || {});
  var core = {};

  // The attributes that people put on elements for tests and for scripts to
  // find them by: they change far less often than classes do.
  var HOOKS = ["data-testid", "data-test-id", "data-test", "data-qa", "data-cy", "data-automation-id", "itemprop"];

  // The most items whose coverage is checked, and the deepest chain of
  // ancestors a selector is built from.
  var MAX_ITEMS = 300;
  var MAX_DEPTH = 4;

  function slice(list) {
    return Array.prototype.slice.call(list || []);
  }

  function uniq(list) {
    var seen = {};
    return list.filter(function (s) {
      if (seen[s]) return false;
      seen[s] = true;
      return true;
    });
  }

  // esc makes a name safe to write in a selector.
  function esc(s) {
    if (global.CSS && typeof global.CSS.escape === "function") return global.CSS.escape(String(s));
    s = String(s);
    var out = "";
    for (var i = 0; i < s.length; i++) {
      var ch = s.charAt(i);
      if (i === 0 && /[0-9]/.test(ch)) out += "\\3" + ch + " ";
      else if (/[a-zA-Z0-9_-]/.test(ch)) out += ch;
      else out += "\\" + ch;
    }
    return out;
  }

  function quote(v) {
    return '"' + String(v).replace(/\\/g, "\\\\").replace(/"/g, '\\"') + '"';
  }

  // matches lists the elements of scope (a document or an element) that a
  // selector picks out, and none when the selector is not valid.
  function matches(selector, scope) {
    try {
      return slice(scope.querySelectorAll(selector));
    } catch (e) {
      return [];
    }
  }

  function sameSet(a, b) {
    if (a.length !== b.length) return false;
    for (var i = 0; i < a.length; i++) {
      if (b.indexOf(a[i]) < 0) return false;
    }
    return true;
  }

  // ---------------------------------------------------------------------
  // Which names are worth selecting by.

  var STATE_WORD = /^(active|selected|current|hover|hovered|focus|focused|open|opened|close|closed|show|shown|hide|hidden|visible|disabled|enabled|loading|loaded|checked|expanded|collapsed|highlight|highlighted|first|last|odd|even|clearfix)$/i;
  var GENERATED_PREFIX = /^(css|sc|jsx|svelte|astro|emotion|ember|_ngcontent|_nghost|ng-tns|ng-star)-/i;

  // stableToken says whether a class or an id looks like something a person
  // chose and will keep, and not a state of the moment (active, is-open) or a
  // name that a build tool generated (css-1x2y3z, Card_title__3xK9Z, bdfBwQ).
  function stableToken(t) {
    if (!t || t.length > 48) return false;
    if (/^[0-9]/.test(t)) return false;
    if (STATE_WORD.test(t) || /^(is|has)-/i.test(t)) return false;
    if (GENERATED_PREFIX.test(t)) return false;
    // A long number: a counter or a key of a database.
    if (/[0-9]{4,}/.test(t)) return false;
    // The hash that CSS modules put after a double underscore.
    if (/__[A-Za-z0-9_-]{4,8}$/.test(t) && /[0-9]/.test(t.slice(t.lastIndexOf("__")))) return false;
    if (/^[A-Za-z0-9]+$/.test(t) && t.length >= 5) {
      // Letters and digits mixed up: a hash. (col12 and item2 are not.)
      if (/[A-Za-z]/.test(t) && /[0-9]/.test(t) && !/^[a-z]+[0-9]{1,2}$/.test(t)) return false;
      // A capital after a small letter every other letter: a hash. (Words
      // written together, CardBody and productCardTitle, are not.)
      var camel = (t.match(/[a-z][A-Z]/g) || []).length;
      if (t.length <= 12 && camel >= 2 && t.length / (camel + 1) < 3) return false;
    }
    return true;
  }

  function classesOf(el) {
    var raw = el.getAttribute ? el.getAttribute("class") : "";
    if (!raw || typeof raw !== "string") return [];
    return uniq(raw.split(/\s+/).filter(stableToken));
  }

  function hookParts(el) {
    var out = [];
    for (var i = 0; i < HOOKS.length; i++) {
      var v = el.getAttribute(HOOKS[i]);
      if (v && v.length <= 64 && !/[0-9]{4,}/.test(v)) out.push("[" + HOOKS[i] + "=" + quote(v) + "]");
    }
    return out;
  }

  function dotted(c) {
    return "." + esc(c);
  }

  function childIndex(el) {
    var i = 1;
    var s = el;
    while ((s = s.previousElementSibling)) i++;
    return i;
  }

  function sameTagPosition(el) {
    var total = 0;
    var index = 0;
    var sibs = el.parentNode ? el.parentNode.children : [];
    for (var i = 0; i < sibs.length; i++) {
      if (sibs[i].localName === el.localName) {
        total++;
        if (sibs[i] === el) index = total;
      }
    }
    return { index: index, total: total };
  }

  // selfCandidates are the selectors that an element can be told apart by on
  // its own, the ones that will last longest first: its id, a test hook, its
  // classes, its tag, and last the place that it has among its siblings.
  function selfCandidates(el, doc) {
    var tag = el.localName;
    var out = [];
    var cls = classesOf(el).slice(0, 3);
    var id = el.id;
    var i;
    if (id && stableToken(id) && !/:/.test(id) && matches("#" + esc(id), doc).length === 1) out.push("#" + esc(id));
    out = out.concat(hookParts(el));
    for (i = 0; i < cls.length; i++) out.push(tag + dotted(cls[i]));
    if (cls.length > 1) out.push(tag + cls.map(dotted).join(""));
    out.push(tag);
    var pos = sameTagPosition(el);
    if (pos.total > 1) out.push(tag + ":nth-of-type(" + pos.index + ")");
    out.push(tag + ":nth-child(" + childIndex(el) + ")");
    return uniq(out);
  }

  // ancestorPart is how an element on the way up is named in a selector: by
  // something it is, not by where it is.
  function ancestorPart(el, doc) {
    var c = selfCandidates(el, doc);
    for (var i = 0; i < c.length; i++) {
      if (!/:nth-/.test(c[i])) return c[i];
    }
    return el.localName;
  }

  // ---------------------------------------------------------------------
  // The repeated item, the root of the request.

  // signatures lists the selectors that the siblings of el that look like it
  // are picked out by, each with the siblings, the most specific first: by a
  // hook that was put there for tests and scripts, by classes, by the tag.
  function signatures(el) {
    var parent = el.parentElement;
    if (!parent) return [];
    var tag = el.localName;
    var cls = classesOf(el).slice(0, 3);
    var sels = hookParts(el);
    var n;
    for (n = cls.length; n >= 1; n--) sels.push(tag + cls.slice(0, n).map(dotted).join(""));
    cls.forEach(function (c) {
      sels.push(tag + dotted(c));
    });
    sels.push(tag);
    var kids = slice(parent.children);
    var out = [];
    uniq(sels).forEach(function (s) {
      var group = kids.filter(function (k) {
        return k.matches(s);
      });
      if (group.length >= 2 && group.indexOf(el) >= 0) out.push({ selector: s, group: group, classes: s !== tag });
    });
    return out;
  }

  // itemFor finds the element that repeats around el: the nearest one, el
  // included, that has siblings that look like it. When nothing repeats it
  // returns null, and the page is one item.
  core.itemFor = function (el) {
    var doc = el.ownerDocument;
    var cur = el;
    while (cur && cur !== doc.body && cur !== doc.documentElement) {
      if (signatures(cur).length) return cur;
      cur = cur.parentElement;
    }
    return null;
  };

  // widerItem is the item that holds item, when there is one.
  core.widerItem = function (item) {
    return item && item.parentElement ? core.itemFor(item.parentElement) : null;
  };

  // qualify makes a selector for the group of items that picks out exactly
  // that group, by the elements that it is in when the selector alone is not
  // enough.
  function qualify(selector, group) {
    var first = group[0];
    var doc = first.ownerDocument;
    if (sameSet(matches(selector, doc), group)) return selector;
    var chain = selector;
    var cur = first.parentElement;
    var depth = 0;
    while (cur && cur !== doc.documentElement && depth < 6) {
      chain = ancestorPart(cur, doc) + " > " + chain;
      if (sameSet(matches(chain, doc), group)) return chain;
      cur = cur.parentElement;
      depth++;
    }
    // By place, from as near as it takes: div.row:nth-child(1) > div.
    chain = selector;
    cur = first.parentElement;
    while (cur && cur !== doc.documentElement) {
      chain = cur.localName + (classesOf(cur).slice(0, 1).map(dotted)[0] || "") + ":nth-child(" + childIndex(cur) + ") > " + chain;
      if (sameSet(matches(chain, doc), group)) return chain;
      cur = cur.parentElement;
    }
    var path = [];
    cur = first.parentElement;
    while (cur && cur !== doc.documentElement) {
      path.unshift(cur.localName + ":nth-child(" + childIndex(cur) + ")");
      cur = cur.parentElement;
    }
    return "html > " + path.join(" > ") + " > " + selector;
  }

  // rootChoices lists the selectors that could be the root of the request for
  // an item, each with how many elements it matches: the items of the list
  // that it is in, or every item that looks like them on the page. The first
  // is the one to start with: the list, by the classes of the item and the
  // most items; a selector of nothing but a tag is the last resort.
  core.rootChoices = function (item) {
    var doc = item.ownerDocument;
    var sigs = signatures(item).slice().sort(function (a, b) {
      if (a.classes !== b.classes) return a.classes ? -1 : 1;
      return b.group.length - a.group.length;
    });
    var choices = [];
    sigs.forEach(function (sig) {
      choices.push({ selector: qualify(sig.selector, sig.group), count: sig.group.length, kind: "list" });
      var everywhere = matches(sig.selector, doc);
      var repeats = everywhere.every(function (e) {
        return signatures(e).some(function (s) {
          return s.selector === sig.selector;
        });
      });
      if (sig.classes && everywhere.length > sig.group.length && repeats) {
        choices.push({ selector: sig.selector, count: everywhere.length, kind: "page" });
      }
    });
    var seen = {};
    return choices.filter(function (c) {
      if (seen[c.selector]) return false;
      seen[c.selector] = true;
      return true;
    });
  };

  // ---------------------------------------------------------------------
  // The fields, relative to the item.

  // fieldSelector finds the selector that picks out el inside item and does
  // the same inside the other items. Of the selectors that find only el in
  // its own item it takes the first that finds something in every item, and
  // failing that the one that finds something in the most.
  core.fieldSelector = function (el, item, items) {
    var doc = el.ownerDocument;
    var scope = item || doc;
    var stop = item || doc.documentElement;
    var all = items && items.length ? items.slice(0, MAX_ITEMS) : [scope];
    var best = null;
    var order = 0;

    function consider(selector) {
      var found = matches(selector, scope);
      if (found.length !== 1 || found[0] !== el) return false;
      var hits = 0;
      var multi = 0;
      for (var i = 0; i < all.length; i++) {
        var n = matches(selector, all[i]).length;
        if (n > 0) hits++;
        if (n > 1) multi++;
      }
      var c = { selector: selector, hits: hits, multi: multi, total: all.length, order: order++ };
      if (!best || c.hits > best.hits || (c.hits === best.hits && c.multi < best.multi)) best = c;
      return c.hits === c.total && c.multi === 0;
    }

    var own = selfCandidates(el, doc);
    var i;
    for (i = 0; i < own.length; i++) {
      if (consider(own[i])) return best;
    }

    // With the elements it is in, as many as it takes.
    var chain = [];
    var cur = el.parentElement;
    var depth = 0;
    var heads = own.slice(0, 3).concat([el.localName + ":nth-child(" + childIndex(el) + ")"]);
    while (cur && cur !== stop && depth < MAX_DEPTH) {
      chain.unshift(ancestorPart(cur, doc));
      for (i = 0; i < heads.length; i++) {
        if (consider(chain.join(" > ") + " > " + heads[i])) return best;
      }
      cur = cur.parentElement;
      depth++;
    }
    if (best) return best;

    // By place alone, which always finds one element.
    var path = [];
    cur = el;
    while (cur && cur !== stop) {
      path.unshift(cur.localName + ":nth-child(" + childIndex(cur) + ")");
      cur = cur.parentElement;
    }
    var lead = item ? ":scope > " : "html > ";
    consider(lead + path.join(" > "));
    return best || { selector: lead + path.join(" > "), hits: 0, multi: 0, total: all.length, order: order };
  };

  // listSelector finds the selector that picks out el and the elements like
  // it inside item, for a field that collects every match, or null when there
  // are none.
  core.listSelector = function (el, item) {
    var doc = el.ownerDocument;
    var scope = item || doc;
    var stop = item || doc.documentElement;
    var heads = selfCandidates(el, doc).filter(function (c) {
      return !/:nth-/.test(c);
    });
    var chain = [];
    var cur = el.parentElement;
    var depth = 0;
    var i;
    function ok(selector) {
      var found = matches(selector, scope);
      return found.length >= 2 && found.indexOf(el) >= 0 ? found.length : 0;
    }
    for (i = 0; i < heads.length; i++) {
      if (/^#/.test(heads[i])) continue;
      var n = ok(heads[i]);
      if (n) return { selector: heads[i], count: n };
    }
    while (cur && cur !== stop && depth < MAX_DEPTH) {
      chain.unshift(ancestorPart(cur, doc));
      for (i = 0; i < heads.length; i++) {
        var sel = chain.join(" > ") + " > " + heads[i];
        var m = ok(sel);
        if (m) return { selector: sel, count: m };
      }
      cur = cur.parentElement;
      depth++;
    }
    return null;
  };

  // ---------------------------------------------------------------------
  // Names and attributes.

  var WORDS = [
    [/^(title|name|heading|headline|h[1-6])$/, "title"],
    [/^(price|cost|amount|fee|rate)$/, "price"],
    [/^(date|time|datetime|published|posted|updated|created)$/, "date"],
    [/^(author|byline|writer|seller|brand|by)$/, "author"],
    [/^(rating|stars|score|review|reviews)$/, "rating"],
    [/^(desc|description|summary|excerpt|snippet|teaser|abstract|subtitle|lead)$/, "description"],
    [/^(category|tag|tags|label|badge|topic|genre)$/, "tag"],
    [/^(image|img|photo|thumbnail|thumb|picture|avatar|cover)$/, "image"],
    [/^(link|url|href)$/, "link"],
    [/^(count|qty|quantity|total|number)$/, "count"],
    [/^(location|city|address|place|country)$/, "location"]
  ];

  function words(s) {
    return String(s || "")
      .replace(/([a-z0-9])([A-Z])/g, "$1 $2")
      .toLowerCase()
      .split(/[^a-z0-9]+/)
      .filter(Boolean);
  }

  // The words that the classes of a utility framework start with: text-lg and
  // p-4 are not names for a value.
  var UTILITY = /^(text|font|bg|border|rounded|flex|grid|gap|items|justify|shadow|space|w|h|p|m|px|py|pt|pb|pl|pr|mx|my|mt|mb|ml|mr|min|max|overflow|opacity|leading|tracking|col|self|place|order|z|top|left|right|bottom|inset|block|inline|hidden|relative|absolute|fixed|truncate|uppercase|lowercase|capitalize|underline|italic|bold|sr)([-_]|$)/;

  // wordName turns a class that is made of words into a name: stock-status
  // gives stock_status. It gives nothing for the others.
  function wordName(c) {
    if (!/^[a-z]+([-_][a-z]+)*$/i.test(c) || c.length > 24 || UTILITY.test(c.toLowerCase())) return "";
    return words(c).join("_");
  }

  core.slug = function (s) {
    return String(s || "")
      .toLowerCase()
      .replace(/[^a-z0-9]+/g, "_")
      .replace(/^_+|_+$/g, "");
  };

  // suggestName gives a field the name that the element suggests, one that is
  // not in taken.
  core.suggestName = function (el, taken) {
    taken = taken || {};
    var sources = [el.getAttribute("itemprop")].concat(classesOf(el), [el.id]);
    var name = "";
    var i;
    var j;
    var k;
    for (i = 0; i < sources.length && !name; i++) {
      var ws = words(sources[i]);
      for (j = 0; j < ws.length && !name; j++) {
        for (k = 0; k < WORDS.length; k++) {
          if (WORDS[k][0].test(ws[j])) {
            name = WORDS[k][1];
            break;
          }
        }
      }
    }
    // A class that is a word or two says more than the tag does: sku, stock-status.
    if (!name) {
      var own = classesOf(el);
      for (i = 0; i < own.length && !name; i++) name = wordName(own[i]);
    }
    if (!name) {
      var tag = el.localName;
      if (/^h[1-6]$/.test(tag)) name = "title";
      else if (tag === "a") name = "link";
      else if (tag === "img") name = "image";
      else if (tag === "time") name = "date";
      else if (tag === "p") name = "text";
      else if (tag === "button") name = "button";
      else name = "field";
    }
    var base = name;
    var n = 1;
    while (taken[name]) {
      n++;
      name = base + "_" + n;
    }
    return name;
  };

  // firstAttribute is what a click on an element reads by default: its text,
  // except where the text is not the point.
  core.firstAttribute = function (el) {
    var tag = el.localName;
    if (tag === "img" || tag === "source" || tag === "video" || tag === "audio" || tag === "iframe") return "src";
    if (tag === "meta") return "content";
    if (tag === "input" || tag === "textarea" || tag === "select") return "value";
    return "";
  };

  // linkAttribute is what a second click on the same element reads: where
  // the link goes, where the image is.
  core.linkAttribute = function (el) {
    var tag = el.localName;
    if (tag === "a" || tag === "link" || tag === "area") return "href";
    if (tag === "img") return "";
    return "";
  };

  // linkTarget finds the element whose address a second click on el reads: el
  // when it is a link, otherwise the link that it is in, inside item. The item
  // itself cannot be a value (a field is looked for inside it), and so it is
  // not one.
  core.linkTarget = function (el, item) {
    var cur = el;
    while (cur && cur.nodeType === 1 && cur !== item) {
      if (core.linkAttribute(cur) && cur.hasAttribute("href")) return cur;
      if (cur === cur.ownerDocument.body) break;
      cur = cur.parentElement;
    }
    return null;
  };

  // ---------------------------------------------------------------------
  // Reading, as the server reads.

  function absolute(u, doc) {
    try {
      return new URL(u, doc.baseURI).href;
    } catch (e) {
      return u || "";
    }
  }

  // read gives the value of a field at an element, as POST /api/v1/extract
  // does: the text that a visitor sees, trimmed, or an attribute, with the
  // addresses made absolute.
  core.read = function (el, field, doc) {
    if (!el) return null;
    var attr = String(field.attribute || "").toLowerCase();
    var v;
    if (!attr || attr === "text") v = (el.innerText != null ? el.innerText : el.textContent) || "";
    else if (attr === "html" || attr === "innerhtml") v = el.innerHTML;
    else if (attr === "outerhtml") v = el.outerHTML;
    else if (attr === "value") v = el.value != null ? String(el.value) : el.getAttribute("value");
    else if (attr === "href" || attr === "src") v = el.getAttribute(attr) ? absolute(el.getAttribute(attr), doc) : null;
    else v = el.getAttribute(field.attribute);
    if (v == null) return null;
    return String(v).trim();
  };

  // preview extracts what the request would, from the page as it is now: how
  // many items the root matches, and the first few.
  core.preview = function (model, doc, count) {
    var roots = model.root ? matches(model.root, doc) : [doc];
    var limit = model.limit > 0 ? model.limit : 1000;
    var shown = roots.slice(0, Math.min(limit, count || 3));
    return {
      total: roots.length,
      items: shown.map(function (r) {
        var item = {};
        (model.fields || []).forEach(function (f) {
          if (!f.name || !f.selector) return;
          var found = matches(f.selector, r);
          if (f.multiple) {
            item[f.name] = found
              .map(function (e) { return core.read(e, f, doc); })
              .filter(function (v) { return v != null; });
          } else {
            item[f.name] = found.length ? core.read(found[0], f, doc) : null;
          }
        });
        return item;
      })
    };
  };

  // ---------------------------------------------------------------------
  // The request, and the commands that send it.

  // buildRequest makes the body of POST /api/v1/extract from a model: the
  // page, the root selector and the fields, with what was left empty left out.
  core.buildRequest = function (model) {
    var req = { url: model.url };
    if (model.root) req.root = model.root;
    var names = {};
    req.fields = [];
    (model.fields || []).forEach(function (f) {
      var name = core.slug(f.name) || "field";
      var base = name;
      var n = 1;
      while (names[name]) {
        n++;
        name = base + "_" + n;
      }
      if (!f.selector) return;
      names[name] = true;
      var out = { name: name, selector: f.selector };
      if (f.attribute && f.attribute !== "text") out.attribute = f.attribute;
      if (f.multiple) out.multiple = true;
      req.fields.push(out);
    });
    if (model.limit > 0) req.limit = Math.floor(model.limit);
    if (model.waitForSelector && model.root) req.waitForSelector = model.root;
    return req;
  };

  core.toJSON = function (req) {
    return JSON.stringify(req, null, 2);
  };

  // shellQuote writes a string so that a POSIX shell reads it back as it is.
  core.shellQuote = function (s) {
    return "'" + String(s).replace(/'/g, "'\\''") + "'";
  };

  // toCurl writes the curl command that sends the request to a server. A key
  // is read from the environment, never written into the command.
  core.toCurl = function (req, opts) {
    opts = opts || {};
    var server = String(opts.server || "http://localhost:9876").replace(/\/+$/, "");
    var lines = ["curl -sS -X POST " + core.shellQuote(server + "/api/v1/extract"), "  -H 'Content-Type: application/json'"];
    if (opts.key) lines.push('  -H "X-API-Key: $SURFMONKEY_API_KEY"');
    lines.push("  -d " + core.shellQuote(JSON.stringify(req)));
    return lines.join(" \\\n");
  };

  // fieldFlag writes a field the way surfmonkey extract --field reads it:
  // NAME=SELECTOR[@ATTRIBUTE], NAME[]=... for a list, and the JSON of the
  // field where an @ in the selector would be taken for the attribute.
  function fieldFlag(f) {
    if (/@/.test(f.selector) || !/^[A-Za-z0-9_.-]+$/.test(f.name)) return JSON.stringify(f);
    return f.name + (f.multiple ? "[]" : "") + "=" + f.selector + (f.attribute ? "@" + f.attribute : "");
  }

  // toCLI writes the surfmonkey extract command that does the same.
  core.toCLI = function (req) {
    var parts = ["surfmonkey extract " + core.shellQuote(req.url)];
    if (req.root) parts.push("--root " + core.shellQuote(req.root));
    (req.fields || []).forEach(function (f) {
      parts.push("--field " + core.shellQuote(fieldFlag(f)));
    });
    if (req.waitForSelector) parts.push("--wait-for-selector " + core.shellQuote(req.waitForSelector));
    if (req.limit) parts.push("--limit " + req.limit);
    return parts.join(" \\\n  ");
  };

  // describe names an element for a person: p.price, a#buy.
  core.describe = function (el) {
    var s = el.localName;
    if (el.id && stableToken(el.id)) return s + "#" + el.id;
    var c = classesOf(el).slice(0, 2);
    return s + c.map(dotted).join("");
  };

  core.matches = matches;
  core.stableToken = stableToken;
  core.version = 1;
  NS.core = core;
})(typeof window !== "undefined" ? window : globalThis);
