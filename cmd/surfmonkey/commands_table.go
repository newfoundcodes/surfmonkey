package main

import (
	"io"

	"github.com/newfoundcodes/surfmonkey/internal/upgrade"
)

// The command table. Everything the binary says about its own commands
// (help, usage errors, completions, man pages) is generated from it, and the
// commands register their flags through it; see commands.go.
//
// Summaries are one line without a final period, descriptions are plain
// paragraphs separated by blank lines (an indented paragraph is kept as is),
// and flag documentation is one sentence.

const remoteExit = "0 on success, 1 when the server refuses the request or cannot be reached, 2 on a usage error."

func init() {
	cli = []*command{
		{
			Name:    "serve",
			Aliases: []string{"server", "run", "start"},
			Default: true,
			Summary: "Start the HTTP server (the default command)",
			Args:    "[flags]",
			Long: `Start the browser pool and the HTTP server, log the address it listens on, and run until SIGINT or SIGTERM, when it stops accepting requests, finishes the ones in flight and closes the sessions.

Where signals exist, SIGHUP re-reads the configuration and applies what can change without a restart; "surfmonkey reload" does the same from another terminal. On Windows the server runs as a service when the Service Control Manager starts it.`,
			Config: true,
			Examples: []example{
				{"surfmonkey serve --config /etc/surfmonkey/config.yaml", "Run with a configuration file"},
				{"surfmonkey serve --server.host 0.0.0.0 --server.port 8080 --security.api-keys key1,key2", "Override settings with flags"},
			},
			Run: cmdServe,
		},
		{
			Name:    "mcp",
			Summary: "Give an AI agent screenshot, page_text, extract and automate as tools (Model Context Protocol)",
			Args:    "[flags]",
			Long: `Run a Model Context Protocol server on standard input and output, so that an AI agent (Claude Code, Claude Desktop, Cursor, VS Code and other MCP clients) can look at web pages. It offers four tools, which are the one-shot operations of the API: screenshot returns an image of a page, page_text its text, extract the records that selectors pick out of it, and automate runs a script of steps (log in, click, fill in, wait, read, capture) in one go.

Without --url the command starts a private browser of its own when the first tool call needs it, under the URL policy of the configuration: private networks, localhost and file URLs are refused unless you allow them (--profile development, or --security.url-policy.allow-localhost, opens pages on your machine). Nothing listens on a port and nothing is kept: the browser, its profile and its cookies go away with the process, and every call uses a new isolated browser context.

With --url (or SURFMONKEY_URL) the command is a bridge to a running server instead and starts no browser. It sends --key, SURFMONKEY_API_KEY or the first of security.apiKeys as the API key.

Standard output carries the protocol and nothing else; the log goes to standard error. The command runs until the client closes standard input or it receives SIGINT or SIGTERM.`,
			Flags: []flagDef{
				opt("url", "URL", "Send the tool calls to the server at URL and start no browser (default SURFMONKEY_URL)"),
				opt("key", "KEY", "API key for the server (default SURFMONKEY_API_KEY, then the first of security.apiKeys)"),
				opt("timeout", "DURATION", "Longest a single tool call may run, 0 for no limit").def("5m"),
				sw("insecure", "Skip TLS certificate verification of the server at --url"),
				opt("max-image-bytes", "N", "Largest screenshot handed to the agent, in bytes; a larger one is refused with advice on asking for less, 0 for no limit").def("5242880"),
				opt("max-text-bytes", "N", "Longest text handed to the agent in one result, in bytes; longer text is cut, 0 for no limit").def("100000"),
				opt("concurrency", "N", "Tool calls that run at the same time").def("4"),
			},
			Config: true,
			Exit:   "0 when the client closed standard input, 1 when the server could not run, 2 on a usage error.",
			Examples: []example{
				{"surfmonkey mcp", "Serve the tools over standard input and output (what an MCP client starts)"},
				{"surfmonkey mcp --profile development", "Let the agent open pages on localhost"},
				{"surfmonkey mcp --url https://render.example.com --key $SURFMONKEY_API_KEY", "Use a shared server instead of a browser on this machine"},
			},
			Run: cmdMCP,
		},
		{
			Name:    "version",
			Aliases: []string{"--version", "-v"},
			Summary: "Print build information",
			Long:    `Print the version, commit, build date and platform of this binary, and the Chromium build it embeds (or that it embeds none and uses a system installation).`,
			Run:     cmdVersion,
		},
		{
			Name:    "openapi",
			Aliases: []string{"spec"},
			Summary: "Print the OpenAPI document",
			Args:    "[-o FILE] [--yaml] [flags]",
			Long:    `Build the OpenAPI document without starting a browser and print it. The configuration decides the info and servers sections and which optional routes (admin, jobs, raw CDP, documentation) are present.`,
			Flags: []flagDef{
				opt("o", "FILE", "Write the document to FILE instead of standard output (a .yaml or .yml extension selects YAML)").file(),
				sw("yaml", "Render YAML instead of JSON"),
			},
			Config: true,
			Examples: []example{
				{"surfmonkey openapi -o openapi.json", "Write the JSON document"},
				{"surfmonkey openapi --yaml --server.public-url https://render.example.com", "Print YAML with another server URL"},
			},
			Run: cmdOpenAPI,
		},
		{
			Name:    "reference",
			Aliases: []string{"ref"},
			Summary: "Print every catalogue (devices, steps, error codes, ...)",
			Args:    "[--json] [-o FILE] [flags]",
			Long:    `Print the catalogues the server publishes under /api/v1/reference: devices, network presets, resource types, error codes, automation steps, permissions, configuration fields, metrics, response headers and more. Without flags it prints a summary with the number of entries of each.`,
			Flags: []flagDef{
				opt("o", "FILE", "Write the catalogue to FILE instead of standard output").file(),
				sw("json", "Print JSON instead of a summary"),
			},
			Config: true,
			Run:    cmdReference,
		},
		{
			Name:    "config",
			Summary: "Write, show, validate and describe the configuration",
			Long: `Work with the configuration: write a commented default file, show the effective configuration after the file, the environment and the flags have been applied, validate it, list every setting with its flag and environment variable, list the profiles (--profile development or production) with the values each sets, or print the JSON Schema that editors use to validate and complete the file.

Without a subcommand, "show" is assumed.`,
			Subs: []*subcommand{
				{Name: "init", Args: "[-o FILE]", Summary: "Write a commented default configuration file (refuses to overwrite)",
					Flags: []flagDef{opt("o", "FILE", "Write the file here instead of standard output").file()}},
				{Name: "show", Summary: "Print the effective configuration (secrets masked)", Config: true},
				{Name: "validate", Summary: "Validate the configuration and exit", Config: true},
				{Name: "env", Aliases: []string{"vars", "flags"}, Summary: "List every setting with its flag, environment variable, type and default"},
				{Name: "profiles", Aliases: []string{"profile"}, Args: "[NAME]", Summary: "List the profiles and the values each one sets",
					Flags: []flagDef{sw("json", "Print the profiles as JSON")}},
				{Name: "schema", Args: "[-o FILE]", Summary: "Print the JSON Schema of the configuration file",
					Flags: []flagDef{opt("o", "FILE", "Write the schema here instead of standard output").file()}},
			},
			Examples: []example{
				{"surfmonkey config init -o surfmonkey.yaml", "Start from the defaults"},
				{"surfmonkey config validate --config surfmonkey.yaml", "Check a file before deploying it"},
				{"surfmonkey config env | column -t -s $'\\t'", "Browse the settings"},
				{"surfmonkey config profiles production", "See what the production profile sets"},
			},
			Run: cmdConfig,
		},
		{
			Name:     "devices",
			Summary:  "List device presets",
			Args:     "[query]",
			Long:     `List the device presets the capture endpoints accept in "device", with their category, viewport, scale factor and whether they emulate touch. A query filters them by name.`,
			Examples: []example{{"surfmonkey devices pixel", "Presets whose name contains pixel"}},
			Run:      cmdDevices,
		},
		{
			Name:    "doctor",
			Aliases: []string{"check"},
			Summary: "Check the configuration, host, browser and a test render",
			Args:    "[flags]",
			Long: `Check the environment Surfmonkey runs in: the configuration, the job store, the embedded browser, the host (shared memory, user namespaces, AppArmor, fonts, clock, open-file limit) and finally a real render. Every warning and failure comes with the exact command or setting that fixes it.

Run it as the service user to reproduce the service's environment.`,
			Flags: []flagDef{
				sw("json", "Print the checks as JSON, for scripts and CI"),
				sw("strict", "Exit with status 1 on warnings too"),
				sw("skip-browser", "Check the host and the configuration only; do not unpack or start the browser"),
			},
			Config: true,
			Exit:   "0 when nothing failed, 1 when a check failed (or warned, with --strict), 2 on a usage or configuration error.",
			Examples: []example{
				{"surfmonkey doctor", "Check this machine"},
				{"surfmonkey doctor --json --strict", "In CI: fail on warnings, print machine readable results"},
			},
			Run: cmdDoctor,
		},
		{
			Name:    "browser",
			Aliases: []string{"chromium", "chrome"},
			Summary: "Inspect or unpack the Chromium build embedded in the binary",
			Long: `Manage the Chromium build embedded in this binary: see where it is unpacked and which browser would run, unpack it ahead of the first start, verify it, remove other versions, and print the pinned versions and the hardening profile.

Every subcommand reads the configuration; browser.bundle-dir (--browser.bundle-dir DIR) is the directory the browser is unpacked into and defaults to the user cache directory.`,
			Subs: []*subcommand{
				{Name: "info", Aliases: []string{"status"}, Summary: "Describe the embedded browser, where it is unpacked and which browser would run", Config: true},
				{Name: "install", Aliases: []string{"unpack", "extract"}, Summary: "Unpack the embedded browser now (done automatically on first start)", Config: true,
					Flags: []flagDef{
						sw("force", "Unpack again even when the installation is valid"),
						sw("warm", "Start the browser once afterwards so font and shader caches are built now instead of on the first request"),
					}},
				{Name: "path", Aliases: []string{"which"}, Summary: "Print the browser executable that serve would use (unpacking it if needed)", Config: true},
				{Name: "verify", Aliases: []string{"check"}, Summary: "Hash the embedded archive, print its hashes and check the unpacked installation", Config: true},
				{Name: "clean", Aliases: []string{"prune"}, Summary: "Remove unpacked browsers of other versions and leftover temporary files", Config: true},
				{Name: "lock", Aliases: []string{"versions"}, Summary: "Print the pinned browser versions (browsers.lock.json)", Config: true},
				{Name: "flags", Aliases: []string{"hardened"}, Summary: "Print the Chromium switches of the hardening profile (browser.hardened)", Config: true},
			},
			Flags: []flagDef{sw("json", "Machine readable output (info, verify, path, lock, flags)")},
			Exit:  "0 on success, 1 when the binary embeds no browser (install) or verification failed (verify), 2 on a usage error.",
			Examples: []example{
				{"surfmonkey browser info", "Which browser is embedded and which one would run"},
				{"surfmonkey browser install --warm --browser.bundle-dir /var/cache/surfmonkey/browser", "Unpack and warm up ahead of the first request"},
			},
			Run: cmdBrowser,
		},
		{
			Name:    "upgrade",
			Summary: "Check whether a newer release exists",
			Args:    "--check [flags]",
			Long: `Compare the installed version with the latest release in the project's release feed and print both, with the embedded browser of each and how to install the newer one for the way this copy was installed. Nothing is downloaded or installed, and nothing is sent but one request for the feed; Surfmonkey never looks for updates by itself.

Run it with --check. Replacing the binary is left to the package manager, installer or container image that put it there.`,
			Flags: []flagDef{
				sw("check", "Compare the installed version with the latest release"),
				opt("feed", "URL", "Release feed: an http(s) address or a file, so a mirror or an offline copy works").def(upgrade.DefaultFeed),
				opt("timeout", "DURATION", "Give up on the feed after this long").def("10s"),
				sw("pre", "Count pre-releases (release candidates) as releases"),
				sw("json", "Print the result as JSON"),
			},
			Examples: []example{
				{"surfmonkey upgrade --check", "Is there a newer release?"},
				{"surfmonkey upgrade --check --json | jq .status", "Read the answer in a script"},
				{"surfmonkey upgrade --check --feed ./feed.xml", "Use a copy of the feed on a host without internet access"},
			},
			Exit: "0 when this copy is the latest release (or newer, or a build from source, or no release exists yet), 3 when a newer release exists, 1 when the feed cannot be read, 2 on a usage error.",
			Run:  cmdUpgrade,
		},
		{
			Name:    "health",
			Aliases: []string{"healthcheck"},
			Summary: "Probe a running server (exit status 0 when healthy)",
			Args:    "[--url URL] [flags]",
			Long:    `Request the health endpoint of a running server and exit with status 0 when it answers 200. The container image uses it as its HEALTHCHECK.`,
			Flags: []flagDef{
				opt("url", "URL", "Health endpoint URL (default: the configured server address)"),
				opt("timeout", "DURATION", "Request timeout").def("5s"),
			},
			Config: true,
			Exit:   "0 when healthy, 1 when the server is unhealthy or cannot be reached, 2 on a usage or configuration error.",
			Run:    cmdHealth,
		},
		{
			Name:    "proxy",
			Summary: "Front several nodes and route sessions to their node",
			Args:    "--node URL [--node URL ...] [flags]",
			Long: `Front a few Surfmonkey nodes with one address. Sessions and jobs are routed to the node that holds them (learned from creation responses, or found by asking the nodes), everything else is spread over the ready nodes, and a node that is draining or out of resources is skipped.

The proxy serves /_proxy/status (JSON), /_proxy/healthz (200 while any node is reachable) and /_proxy/readyz (200 while any node is ready). Send Surfmonkey-Proxy-Node: NAME to pin a request to one node.`,
			Flags: []flagDef{
				opt("listen", "ADDR", "Address to listen on").def("127.0.0.1:8080"),
				opt("node", "URL", `A node base URL, repeatable; "name=URL" fixes the name (also SURFMONKEY_PROXY_NODES, comma separated)`).many(),
				opt("health-interval", "DURATION", "How often /readyz of every node is checked").def("5s"),
				opt("timeout", "DURATION", "Health check, probe and connect timeout").def("3s"),
				opt("affinity-cookie", "NAME", "Route requests carrying this cookie (the nodes' server.affinity.cookie) to the node it names"),
				opt("retry-body-limit", "BYTES", "Largest request body kept for a replay on another node").def("4194304"),
				opt("tls-cert", "FILE", "Serve TLS with this certificate (together with --tls-key)").file(),
				opt("tls-key", "FILE", "Private key of --tls-cert").file(),
				opt("log-level", "LEVEL", "Log level").def("info").oneOf("debug", "info", "warn", "error"),
				opt("log-format", "FORMAT", "Log format; native hands records to the platform's own log").def("text").oneOf("text", "json", "native"),
			},
			Examples: []example{
				{"surfmonkey proxy --listen 0.0.0.0:8080 --node render-1=http://10.0.0.11:9876 --node render-2=http://10.0.0.12:9876", "Two nodes behind one address"},
			},
			Run: cmdProxy,
		},
		{
			Name:    "keys",
			Summary: "Manage API keys, offline or against a running server",
			Long: `Mint and hash API keys without a server, or manage the named keys of a running server through its admin API (an admin key is needed).

Scopes: capture (one-shot renders, batches, automation, jobs), sessions (sessions and pages), cdp (raw DevTools passthrough) and admin.

Keys defined in security.keys belong to the configuration file: change them there and run "surfmonkey reload". Secrets are shown once, when a key is created or rotated.`,
			Subs: []*subcommand{
				{Name: "generate", Aliases: []string{"new"}, Args: "[--name NAME] [--scopes a,b]", Summary: "Print a fresh API key and the security.keys entry that stores only its sha256 (no server needed)",
					Flags: []flagDef{
						opt("name", "NAME", "Key name for the configuration entry"),
						opt("scopes", "SCOPES", "Comma separated scopes (default capture,sessions)"),
						sw("json", "Print JSON instead of YAML"),
					}},
				{Name: "hash", Args: "KEY", Summary: "Print the sha256:<hex> form of an existing key for security.keys[].hash; reads standard input when KEY is -"},
				{Name: "list", Aliases: []string{"ls"}, Summary: "Every named key with its scopes, expiry and last use", Remote: remoteTable, Config: true},
				{Name: "get", Aliases: []string{"show", "info"}, Args: "NAME...", Summary: "Show keys", Remote: remoteTable, Config: true},
				{Name: "create", Aliases: []string{"add"}, Args: "NAME [flags]", Summary: "Mint a key; its secret is printed once", Remote: remoteTable, Config: true, Flags: keyFlagDefs(false)},
				{Name: "update", Aliases: []string{"set"}, Args: "NAME [flags]", Summary: "Change scopes, expiry, allowed hosts or metadata", Remote: remoteTable, Config: true, Flags: keyFlagDefs(true)},
				{Name: "enable", Args: "NAME...", Summary: "Accept keys again", Remote: remoteTable, Config: true},
				{Name: "disable", Args: "NAME...", Summary: "Refuse keys without deleting them", Remote: remoteTable, Config: true},
				{Name: "rotate", Args: "NAME [--grace DURATION]", Summary: "Issue a new secret; the old one keeps working for the grace period", Remote: remoteTable, Config: true,
					Flags: []flagDef{
						opt("grace", "DURATION", "How long the old secret stays valid, as a Go duration (default security.keyRotationGrace; 0 ends it now)"),
						sw("quiet", "Print only the secret"),
					}},
				{Name: "revoke", Aliases: []string{"delete", "rm"}, Args: "NAME...", Summary: "Delete keys created through the API", Remote: remoteTable, Config: true},
			},
			Exit: "0 on success, 1 when the server refuses the request or cannot be reached, 2 on a usage error.",
			Examples: []example{
				{"surfmonkey keys generate --name ci --scopes capture", "Mint a key for the configuration file"},
				{"surfmonkey keys create reports --scopes capture --expires-in 720h", "Create a key on a running server"},
				{"surfmonkey keys rotate reports --grace 1h --quiet", "Replace a secret and print the new one"},
			},
			Run: cmdKeys,
		},
		{
			Name:    "sessions",
			Aliases: []string{"session"},
			Summary: "List and close the browser sessions of a running server",
			Long:    `Inspect and close the browser sessions of a running server through its admin API.`,
			Subs: []*subcommand{
				{Name: "list", Aliases: []string{"ls"}, Args: "[--all]", Summary: "List open sessions with their age, idle time and pages",
					Flags: []flagDef{sw("all", "Include the short-lived sessions of one-shot requests")}},
				{Name: "kill", Aliases: []string{"close", "rm", "delete"}, Args: "ID...\n--all --yes", Summary: "Close sessions by id, or every session",
					Flags: []flagDef{sw("all", "Close every session"), sw("yes", "Confirm --all")}},
			},
			Remote:   remoteTable,
			Config:   true,
			Exit:     remoteExit,
			Examples: []example{{"surfmonkey sessions list", "On the host that runs the server"}, {"surfmonkey sessions kill --all --yes --url https://render.example.com --key $KEY", "From anywhere"}},
			Run:      cmdSessions,
		},
		{
			Name:    "jobs",
			Aliases: []string{"job"},
			Summary: "List and cancel the asynchronous jobs of a running server",
			Long:    `Inspect and cancel the asynchronous jobs of a running server through its admin API.`,
			Subs: []*subcommand{
				{Name: "list", Aliases: []string{"ls"}, Args: "[--status S] [--type T] [-q TEXT] [--limit N]", Summary: "List jobs, newest first",
					Flags: []flagDef{
						opt("status", "STATUS", "Comma separated statuses: queued, running, succeeded, failed, canceled"),
						opt("type", "TYPE", "Comma separated job types, e.g. screenshot,pdf"),
						opt("q", "TEXT", "Text matched against id, type, callback URL, metadata and error"),
						opt("limit", "N", "How many jobs to list; 0 lists them all").def("50"),
					}},
				{Name: "get", Aliases: []string{"show", "info"}, Args: "ID", Summary: "Show one job"},
				{Name: "cancel", Aliases: []string{"stop"}, Args: "ID...", Summary: "Cancel queued or running jobs"},
				{Name: "delete", Aliases: []string{"rm"}, Args: "ID...", Summary: "Delete finished jobs and their results"},
				{Name: "stats", Summary: "Queue counters: queued, running, workers and outcomes"},
			},
			Remote:   remoteTable,
			Config:   true,
			Exit:     remoteExit,
			Examples: []example{{"surfmonkey jobs list --status failed --limit 10", "The ten newest failures"}, {"surfmonkey jobs cancel 7f3a9c", "Stop a job"}},
			Run:      cmdJobs,
		},
		{
			Name:    "reload",
			Summary: "Ask a running server to re-read its configuration",
			Args:    "[--dry-run] [flags]",
			Long: `Ask a running server to re-read its configuration and apply what can change without a restart: the URL policy, limits, resource guard thresholds, render cache settings, log level, request sampling, named keys and registered scripts. Sessions are not touched. The answer lists what was applied and what still needs a restart.

It does what SIGHUP does, and works where there is no shell to send a signal from (containers, Kubernetes, Windows).`,
			Flags:    []flagDef{sw("dry-run", "Validate the configuration and show what a reload would change, without applying anything")},
			Remote:   remoteTable,
			Config:   true,
			Exit:     remoteExit,
			Examples: []example{{"surfmonkey reload --dry-run", "Preview the change"}, {"surfmonkey reload", "Apply it"}},
			Run:      cmdReload,
		},
		{
			Name:    "profile",
			Aliases: []string{"pprof"},
			Summary: "Capture a CPU, heap or other Go profile from a running server",
			Long: `Capture a Go profile from a running server through /debug/pprof (an admin key is required and telemetry.pprof.enabled must be on).

Analyse the result with "go tool pprof FILE" or, for a trace, "go tool trace FILE".`,
			SubWord: "kind",
			Subs: []*subcommand{
				{Name: "cpu", Aliases: []string{"profile"}, Summary: "CPU profile over --seconds (default 30)"},
				{Name: "heap", Summary: "Live heap allocations"},
				{Name: "allocs", Summary: "All allocations since start"},
				{Name: "goroutine", Summary: "Goroutine stacks"},
				{Name: "block", Summary: "Blocking profile (needs runtime.SetBlockProfileRate)"},
				{Name: "mutex", Summary: "Mutex contention"},
				{Name: "threadcreate", Summary: "Thread creation"},
				{Name: "trace", Summary: "Execution trace over --seconds (default 5)"},
			},
			Flags: []flagDef{
				opt("o", "FILE", "Output file (default surfmonkey-<kind>-<time>.pprof or .trace; - for standard output)").file(),
				opt("seconds", "N", "Duration of cpu and trace captures"),
				sw("text", "Print the profile as text instead of saving it (all kinds except cpu and trace)"),
			},
			Remote:   remotePlain,
			Config:   true,
			Exit:     remoteExit,
			Examples: []example{{"surfmonkey profile cpu --seconds 30 -o cpu.pprof", "Thirty seconds of CPU"}, {"surfmonkey profile heap --text", "Live allocations as text"}},
			Run:      cmdProfile,
		},
		{
			Name:    "shot",
			Aliases: []string{"screenshot"},
			Summary: "Take a screenshot without starting the server",
			Args:    "<url> [flags]",
			Long:    `Start a private browser, capture the page and exit; no server is needed. Private network and file URLs are allowed, as the command runs on your own machine.`,
			Flags:   captureFlags(false),
			Config:  true,
			Examples: []example{
				{"surfmonkey shot https://example.com -o example.png --full", "A full page screenshot"},
				{"surfmonkey shot https://example.com --device \"iPhone 15\"", "As a phone"},
			},
			Run: func(args []string, stdout, stderr io.Writer) int { return cmdCapture(args, stdout, stderr, false) },
		},
		{
			Name:    "pdf",
			Summary: "Print a page to PDF without starting the server",
			Args:    "<url> [flags]",
			Long:    `Start a private browser, print the page to PDF and exit; no server is needed. Private network and file URLs are allowed, as the command runs on your own machine.`,
			Flags:   captureFlags(true),
			Config:  true,
			Examples: []example{
				{"surfmonkey pdf https://example.com -o page.pdf --format A4", "An A4 PDF"},
			},
			Run: func(args []string, stdout, stderr io.Writer) int { return cmdCapture(args, stdout, stderr, true) },
		},
		{
			Name:    "extract",
			Summary: "Scrape structured records from a page without starting the server",
			Args:    "[url] [flags]",
			Long: `Open the page in a private browser, read the records that selectors pick out of it and print them; no server is needed. This is POST /api/v1/extract of the API run inside the command: the flags fill in the request that the endpoint takes, --data takes the whole request as JSON (a flag overrides its field), and the answer is the API's own.

--root is the selector of the repeated items (without it the page is one item), and each --field names a value to read from an item: NAME=SELECTOR reads the text, NAME=SELECTOR@ATTRIBUTE an attribute (html and outerHTML give markup), NAME[]=SELECTOR every match as a list, and NAME=xpath:EXPRESSION an XPath. A field with options (regex, default, trim) is a JSON object, the field of the API. Records are printed as a JSON array, as JSON Lines or as CSV (--format); --json prints the whole response, with the metadata of the load.

The page is a URL, a host name or the path of a file; --html renders HTML from a file or from standard input instead. Private network and file URLs are allowed, as the command runs on your own machine; the allow and deny lists of the configuration still apply.`,
			Flags: append([]flagDef{
				opt("root", "SELECTOR", "Selector of the repeated items (default: the page is one item)"),
				opt("field", "FIELD", "A value to read from each item: NAME=SELECTOR, NAME=SELECTOR@ATTRIBUTE, NAME[]=SELECTOR for every match, NAME=xpath:EXPRESSION, or a JSON object; repeat for several").many(),
				opt("limit", "N", "Most items to return"),
				opt("frame-selector", "SELECTOR", "Read inside the iframe that this selector matches"),
				opt("format", "FORMAT", "How the records are printed").def("json").oneOf("json", "jsonl", "csv"),
			}, oneShotFlagDefs("the records")...),
			Config: true,
			Exit:   oneShotExit,
			Examples: []example{
				{"surfmonkey extract https://example.com --field title=h1 --field 'links[]=a@href'", "The heading and every link target of a page"},
				{"surfmonkey extract https://example.com/blog --root article --field title=h2 --field 'url=h2 a@href' --limit 10", "Ten records of a list"},
				{"surfmonkey extract page.html --root tr --field 'cells[]=td' --format csv -o rows.csv", "A local file as CSV"},
				{"surfmonkey extract --data @spec.json", "The request of the API, kept in a file"},
			},
			Run: cmdExtract,
		},
		{
			Name:    "content",
			Summary: "Print the rendered HTML or the visible text of a page without starting the server",
			Args:    "[url] [flags]",
			Long: `Open the page in a private browser, let its scripts run and print the HTML that results, or with --text the text that a visitor sees; no server is needed. This is POST /api/v1/content (or /api/v1/text) of the API run inside the command: the flags fill in the request that the endpoint takes, --data takes the whole request as JSON (a flag overrides its field), and --json prints the API's response with the metadata of the load.

--selector limits the answer to one element. The page is a URL, a host name or the path of a file; --html renders HTML from a file or from standard input instead. Private network and file URLs are allowed, as the command runs on your own machine; the allow and deny lists of the configuration still apply.`,
			Flags: append([]flagDef{
				opt("selector", "SELECTOR", "Print only this element (CSS, text=, role=, … chained with >>)"),
				sw("text", "Print the visible text instead of the HTML"),
				sw("text-content", "With --text: the text content of the elements, not what is visible"),
				opt("frame-selector", "SELECTOR", "Read inside the iframe that this selector matches"),
			}, oneShotFlagDefs("the content")...),
			Config: true,
			Exit:   oneShotExit,
			Examples: []example{
				{"surfmonkey content https://example.com --wait networkidle -o page.html", "The HTML after the scripts ran"},
				{"surfmonkey content https://example.com --text --selector article", "The text of one element"},
				{"cat page.html | surfmonkey content --html - --text", "The text of HTML from a pipe"},
			},
			Run: cmdContent,
		},
		{
			Name:    "har",
			Summary: "Export a HAR of a page load without starting the server",
			Args:    "[url] [flags]",
			Long: `Open the page in a private browser and print the HTTP Archive (HAR 1.2) of everything it loaded; no server is needed. This is POST /api/v1/har of the API run inside the command: the flags fill in the request that the endpoint takes, --data takes the whole request as JSON (a flag overrides its field), and --json prints the API's response with the metadata of the load instead of the HAR alone.

The page is a URL, a host name or the path of a file; --html renders HTML from a file or from standard input instead. Private network and file URLs are allowed, as the command runs on your own machine; the allow and deny lists of the configuration still apply.`,
			Flags: append([]flagDef{
				sw("include-bodies", "Include the bodies of the responses (the HAR can get large)"),
			}, oneShotFlagDefs("the HAR")...),
			Config: true,
			Exit:   oneShotExit,
			Examples: []example{
				{"surfmonkey har https://example.com -o example.har", "A HAR to open in a browser's developer tools"},
				{"surfmonkey har https://example.com | jq '.log.entries | length'", "How many requests the page makes"},
			},
			Run: cmdHAR,
		},
		{
			Name:    "completion",
			Summary: "Print the shell completion script",
			Long: `Print a completion script for bash, zsh or fish. It completes commands, subcommands, flags, the accepted values of enumerated flags and the paths of file and directory flags, including every --<section>.<key> setting.

Packages install the scripts where the shells look for them. Otherwise load one for the current shell, or write it where your shell reads completions.`,
			SubWord: "shell",
			Subs: []*subcommand{
				{Name: "bash", Summary: "Print the bash completion script"},
				{Name: "zsh", Summary: "Print the zsh completion script"},
				{Name: "fish", Summary: "Print the fish completion script"},
			},
			Flags: []flagDef{opt("o", "FILE", "Write the script to FILE instead of standard output").file()},
			Examples: []example{
				{"source <(surfmonkey completion bash)", "Load it into the current bash"},
				{"surfmonkey completion zsh > \"${fpath[1]}/_surfmonkey\"", "Install it for zsh"},
				{"surfmonkey completion fish > ~/.config/fish/completions/surfmonkey.fish", "Install it for fish"},
			},
			Run: cmdCompletion,
		},
		{
			Name:     "man",
			Summary:  "Print or write the manual pages",
			Args:     "[command] [--dir DIR]",
			Long:     `Print the manual page of surfmonkey, or of one command, in roff format, or write all of them (surfmonkey.1 and surfmonkey-<command>.1) into a directory. Packages install them already; use this for a tarball or a source build.`,
			Flags:    []flagDef{opt("dir", "DIR", "Write every page into DIR instead of printing one").dir()},
			Operands: "commands",
			Examples: []example{
				{"surfmonkey man sessions | man -l -", "Read the page of one command"},
				{"surfmonkey man --dir /usr/local/share/man/man1", "Install every page"},
			},
			Run: cmdMan,
		},
		{
			Name:     "help",
			Aliases:  []string{"--help", "-h"},
			Summary:  "Show help for the binary or for one command",
			Args:     "[command [subcommand]]",
			Long:     `Show the commands of the binary, or the usage, flags and examples of one command or subcommand. Every command also prints its help with -h.`,
			Operands: "commands",
			Run:      cmdHelp,
		},
	}
	indexCommands()
}

// keyFlagDefs are the flags of "keys create" and "keys update".
func keyFlagDefs(update bool) []flagDef {
	if update {
		return []flagDef{
			opt("scopes", "SCOPES", "Comma separated scopes: capture, sessions, cdp, admin (empty restores the defaults)"),
			opt("hosts", "HOSTS", "Comma separated host globs the key may navigate to (empty removes the restriction)"),
			opt("expires-in", "DURATION", "Lifetime as a Go duration, e.g. 720h for 30 days"),
			opt("expires-at", "TIME", "Absolute expiry (RFC 3339)"),
			sw("no-expiry", "Remove the expiry"),
			opt("meta", "KEY=VALUE", "Metadata; repeat for several (an empty value clears them all)").many(),
		}
	}
	return []flagDef{
		opt("scopes", "SCOPES", "Comma separated scopes: capture, sessions, cdp, admin (default capture,sessions)"),
		opt("hosts", "HOSTS", "Comma separated host globs the key may navigate to"),
		opt("expires-in", "DURATION", "Lifetime as a Go duration, e.g. 720h for 30 days"),
		opt("expires-at", "TIME", "Absolute expiry (RFC 3339)"),
		opt("meta", "KEY=VALUE", "Metadata; repeat for several").many(),
		opt("tenant", "NAME", "Tenant the key belongs to (must exist in security.tenants)"),
		sw("quiet", "Print only the secret"),
	}
}

// captureFlags are the flags of "shot" and "pdf". A PDF has no selector, full
// page switch or image quality.
func captureFlags(pdf bool) []flagDef {
	wait := opt("wait", "STRATEGY", "Wait strategy").def("load").oneOf("load", "domcontentloaded", "networkidle")
	device := opt("device", "NAME", "Device preset (surfmonkey devices lists them)")
	width := opt("width", "PIXELS", "Viewport width (with --height)")
	height := opt("height", "PIXELS", "Viewport height (with --width)")
	if pdf {
		return []flagDef{
			opt("o", "FILE", "Output file (default page.pdf)").file(),
			device,
			wait,
			opt("format", "FORMAT", "Paper format").oneOf("A3", "A4", "A5", "Letter", "Legal", "Tabloid"),
			width,
			height,
		}
	}
	return []flagDef{
		opt("o", "FILE", "Output file (default screenshot.png)").file(),
		device,
		wait,
		opt("format", "FORMAT", "Image format (default: from the extension of the output file, else png)").oneOf("png", "jpeg", "webp"),
		opt("selector", "SELECTOR", "Capture only this element"),
		sw("full", "Capture the full page"),
		width,
		height,
		opt("quality", "N", "Image quality for jpeg and webp"),
	}
}
