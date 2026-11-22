// Reads every file of a Bruno collection directory with Bruno's own parser,
// @usebruno/lang, and fails on the first file it cannot read or on a request
// that has no method or URL.
//
//   NODE_PATH=$(npm root -g) node parse-bruno.js surfmonkey-bruno
//
// With the Bruno CLI installed globally (npm install --global @usebruno/cli) the parser is
// the one the CLI itself uses, which npm keeps inside the CLI's own folder.
const fs = require("node:fs");
const path = require("node:path");

function loadParser() {
  try {
    return require("@usebruno/lang");
  } catch (err) {
    if (err.code !== "MODULE_NOT_FOUND") throw err;
  }
  const cli = path.dirname(require.resolve("@usebruno/cli/package.json"));
  return require(require.resolve("@usebruno/lang", { paths: [cli] }));
}

const lang = loadParser();

const root = process.argv[2];
if (!root) {
  console.error("usage: node parse-bruno.js COLLECTION_DIR");
  process.exit(2);
}

const counts = { requests: 0, folders: 0, environments: 0, scripts: 0 };
const failures = [];

function parse(file) {
  const rel = path.relative(root, file).split(path.sep).join("/");
  const text = fs.readFileSync(file, "utf8");
  if (rel.startsWith("environments/")) {
    lang.bruToEnvJsonV2(text);
    counts.environments++;
  } else if (rel === "collection.bru" || path.basename(rel) === "folder.bru") {
    lang.collectionBruToJson(text);
    counts.folders++;
  } else {
    const request = lang.bruToJsonV2(text);
    if (!request.http || !request.http.method || !request.http.url) {
      throw new Error("no method or url");
    }
    counts.requests++;
    if (request.script && request.script.res) counts.scripts++;
  }
}

function walk(dir) {
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const file = path.join(dir, entry.name);
    if (entry.isDirectory()) {
      walk(file);
    } else if (entry.name.endsWith(".bru")) {
      try {
        parse(file);
      } catch (err) {
        failures.push(`${file}: ${String(err.message).slice(0, 200)}`);
      }
    }
  }
}

walk(root);
JSON.parse(fs.readFileSync(path.join(root, "bruno.json"), "utf8"));
for (const f of failures) console.error(f);
if (failures.length > 0 || counts.requests === 0) {
  console.error(`${root}: ${failures.length} files Bruno cannot read`);
  process.exit(1);
}
console.log(`${root}: ${counts.requests} requests, ${counts.folders} folder files, ${counts.environments} environment, ${counts.scripts} with a script: all read by @usebruno/lang`);
