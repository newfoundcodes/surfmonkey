import * as assert from "node:assert";
import * as pulumi from "@pulumi/pulumi";
import { build } from "../program";
import { readSettings } from "../settings";

// Pulumi's mock engine answers every resource and function call in memory, so
// the program runs for real without a cloud account or the Pulumi CLI.
interface Created {
    type: string;
    name: string;
    inputs: any;
}
let created: Created[] = [];

function mocks() {
    created = [];
    pulumi.runtime.setMocks({
        newResource: (args: pulumi.runtime.MockResourceArgs) => {
            created.push({ type: args.type, name: args.name, inputs: args.inputs });
            return {
                id: `${args.name}-id`,
                state: {
                    ...args.inputs,
                    // What the real providers compute.
                    name: args.inputs.name ?? args.name,
                    secretId: args.inputs.secretId,
                    email: `${args.inputs.accountId}@${args.inputs.project}.iam.gserviceaccount.com`,
                    version: "1",
                    uri: `https://${args.inputs.name}-abc123-uc.a.run.app`,
                    result: "AbCdEfGhIjKlMnOpQrStUvWxYz0123456789abcd",
                },
            };
        },
        call: (args: pulumi.runtime.MockCallArgs) => args.inputs,
    }, "surfmonkey-gcp-cloud-run", "test", false);
}

// A value the program marks secret reaches the engine wrapped in this object.
const secretSignature = "4dabf18193072939515e22adb298388d";
const plain = (v: any) => (v !== null && typeof v === "object" && secretSignature in v ? v.value : v);

const resolved = <T>(output: pulumi.Input<T>): Promise<T> =>
    new Promise((resolve) => {
        pulumi.output(output).apply((value) => resolve(value as T));
    });

// Builds the stack from stack configuration given the way `pulumi config set` does.
async function stack(config: Record<string, string>) {
    mocks();
    pulumi.runtime.setAllConfig(Object.fromEntries(
        Object.entries(config).map(([k, v]) => [`surfmonkey-gcp-cloud-run:${k}`, v]),
    ));
    const result = build(readSettings(new pulumi.Config()));
    // A resource has a URN once its registration reached the engine.
    const resources = (Object.values(result) as unknown[]).flat().filter((r): r is pulumi.Resource => r instanceof pulumi.Resource);
    await Promise.all(resources.map((r) => resolved(r.urn)));
    return result;
}

const of = (type: string) => created.filter((r) => r.type === type);
const one = (type: string) => {
    assert.strictEqual(of(type).length, 1, `${type}: ${of(type).length} created`);
    return of(type)[0].inputs;
};
const service = () => one("gcp:cloudrunv2/service:Service");
const container = () => service().template.containers[0];
const env = () => Object.fromEntries(container().envs.map((e: any) => [e.name, e]));

const base = { projectId: "my-project", surfmonkeyVersion: "1.0.0" };

describe("the Surfmonkey Cloud Run program", () => {
    it("runs the public image on the second generation with one request per browser slot", async () => {
        const result = await stack(base);
        const s = service();
        assert.strictEqual(s.project, "my-project");
        assert.strictEqual(s.location, "us-central1");
        assert.strictEqual(s.ingress, "INGRESS_TRAFFIC_ALL");
        assert.strictEqual(s.deletionProtection, false);
        const t = s.template;
        assert.strictEqual(t.executionEnvironment, "EXECUTION_ENVIRONMENT_GEN2");
        assert.strictEqual(t.maxInstanceRequestConcurrency, 4);
        assert.strictEqual(t.sessionAffinity, true);
        assert.strictEqual(t.timeout, "330s");
        assert.deepStrictEqual(t.scaling, { minInstanceCount: 1, maxInstanceCount: 3 });
        assert.strictEqual(t.volumes, undefined, "Cloud Run allows no volume under /dev, so there is none for /dev/shm");

        const c = container();
        assert.strictEqual(c.image, "ghcr.io/newfoundcodes/surfmonkey:1.0.0");
        assert.deepStrictEqual(c.ports, { containerPort: 9876 });
        assert.deepStrictEqual(c.resources, { limits: { cpu: "2", memory: "4Gi" }, cpuIdle: false, startupCpuBoost: true });
        assert.strictEqual(c.startupProbe.httpGet.path, "/readyz");
        assert.strictEqual(c.livenessProbe.httpGet.path, "/livez");
        assert.strictEqual(c.startupProbe.httpGet.port, 9876);
        assert.strictEqual(await resolved(result.image), "ghcr.io/newfoundcodes/surfmonkey:1.0.0");
        assert.strictEqual(await resolved(result.service.uri), "https://surfmonkey-abc123-uc.a.run.app");
    });

    it("passes the settings that Cloud Run needs and keeps the key in Secret Manager", async () => {
        await stack(base);
        const e = env();
        assert.strictEqual(e.SURFMONKEY_SECURITY_MAX_CONCURRENT_REQUESTS.value, "4");
        assert.strictEqual(e.SURFMONKEY_BROWSER_ARGS.value, "--disable-dev-shm-usage");
        assert.strictEqual(e.SURFMONKEY_LIMITS_GUARDS_MIN_FREE_SHM_BYTES.value, "0");
        assert.strictEqual(e.SURFMONKEY_SERVER_SHUTDOWN_TIMEOUT.value, "8s");
        assert.strictEqual(e.SURFMONKEY_SECURITY_API_KEYS.value, undefined, "the key itself is not in the service definition");
        assert.strictEqual(e.SURFMONKEY_SECURITY_API_KEYS.valueSource.secretKeyRef.version, "1");
        assert.ok(await resolved(e.SURFMONKEY_SECURITY_API_KEYS.valueSource.secretKeyRef.secret), "names the secret");

        assert.strictEqual(one("gcp:secretmanager/secret:Secret").secretId, "surfmonkey-api-key");
        assert.deepStrictEqual(one("gcp:secretmanager/secret:Secret").replication, { auto: {} });
        assert.strictEqual(plain(one("gcp:secretmanager/secretVersion:SecretVersion").secretData) !== undefined, true);

        const access = one("gcp:secretmanager/secretIamMember:SecretIamMember");
        assert.strictEqual(access.role, "roles/secretmanager.secretAccessor");
        assert.match(await resolved(access.member), /^serviceAccount:surfmonkey@my-project\.iam\.gserviceaccount\.com$/);
    });

    it("generates a key of 40 letters and digits unless given one", async () => {
        let result = await stack(base);
        assert.match(await resolved(result.apiKey), /^[A-Za-z0-9]{40}$/);
        result = await stack({ ...base, apiKey: "my-own-key" });
        assert.strictEqual(await resolved(result.apiKey), "my-own-key");
        assert.strictEqual(plain(one("gcp:secretmanager/secretVersion:SecretVersion").secretData), "my-own-key");
    });

    it("lets extraEnvironment add and override settings", async () => {
        await stack({ ...base, extraEnvironment: JSON.stringify({ SURFMONKEY_SESSIONS_MAX: "16", SURFMONKEY_SERVER_SHUTDOWN_TIMEOUT: "5s" }) });
        const e = env();
        assert.strictEqual(e.SURFMONKEY_SESSIONS_MAX.value, "16");
        assert.strictEqual(e.SURFMONKEY_SERVER_SHUTDOWN_TIMEOUT.value, "5s");
        assert.strictEqual(container().envs.filter((x: any) => x.name === "SURFMONKEY_SERVER_SHUTDOWN_TIMEOUT").length, 1);
    });

    it("sizes the service from the slots, the bounds and the machine", async () => {
        await stack({ ...base, slots: "8", cpu: "4", memory: "8Gi", minInstances: "0", maxInstances: "1", requestTimeoutSeconds: "600", region: "europe-west1" });
        assert.strictEqual(service().location, "europe-west1");
        assert.strictEqual(service().template.maxInstanceRequestConcurrency, 8);
        assert.strictEqual(service().template.timeout, "600s");
        assert.deepStrictEqual(service().template.scaling, { minInstanceCount: 0, maxInstanceCount: 1 });
        assert.deepStrictEqual(container().resources.limits, { cpu: "4", memory: "8Gi" });
        assert.strictEqual(env().SURFMONKEY_SECURITY_MAX_CONCURRENT_REQUESTS.value, "8");
    });

    it("enables the three APIs unless told not to", async () => {
        await stack(base);
        assert.deepStrictEqual(of("gcp:projects/service:Service").map((r) => r.inputs.service).sort(),
            ["artifactregistry.googleapis.com", "run.googleapis.com", "secretmanager.googleapis.com"]);
        assert.ok(of("gcp:projects/service:Service").every((r) => r.inputs.disableOnDestroy === false));
        await stack({ ...base, enableApis: "false" });
        assert.strictEqual(of("gcp:projects/service:Service").length, 0);
    });

    it("stays private unless allowUnauthenticated is on", async () => {
        await stack(base);
        assert.strictEqual(of("gcp:cloudrunv2/serviceIamMember:ServiceIamMember").length, 0);
        await stack({ ...base, allowUnauthenticated: "true" });
        const member = one("gcp:cloudrunv2/serviceIamMember:ServiceIamMember");
        assert.strictEqual(member.role, "roles/run.invoker");
        assert.strictEqual(member.member, "allUsers");
        assert.strictEqual(member.location, "us-central1");
    });

    it("runs another image when given one, without a version", async () => {
        await stack({ projectId: "my-project", image: "us-docker.pkg.dev/my-project/images/surfmonkey:custom" });
        assert.strictEqual(container().image, "us-docker.pkg.dev/my-project/images/surfmonkey:custom");
        assert.strictEqual(of("gcp:artifactregistry/repository:Repository").length, 0);
    });

    it("pulls through an Artifact Registry remote repository for ghcr.io when asked to", async () => {
        await stack({ ...base, proxyGhcrInArtifactRegistry: "true" });
        const repo = one("gcp:artifactregistry/repository:Repository");
        assert.strictEqual(repo.repositoryId, "surfmonkey-ghcr");
        assert.strictEqual(repo.mode, "REMOTE_REPOSITORY");
        assert.strictEqual(repo.format, "DOCKER");
        assert.deepStrictEqual(repo.remoteRepositoryConfig, { dockerRepository: { customRepository: { uri: "https://ghcr.io" } } });
        assert.strictEqual(container().image, "us-central1-docker.pkg.dev/my-project/surfmonkey-ghcr/newfoundcodes/surfmonkey:1.0.0");
    });

    it("labels what takes labels", async () => {
        await stack({ ...base, labels: JSON.stringify({ team: "qa" }), proxyGhcrInArtifactRegistry: "true" });
        assert.deepStrictEqual(service().labels, { team: "qa" });
        assert.deepStrictEqual(one("gcp:secretmanager/secret:Secret").labels, { team: "qa" });
        assert.deepStrictEqual(one("gcp:artifactregistry/repository:Repository").labels, { team: "qa" });
    });

    const refused: [string, Record<string, string>, RegExp][] = [
        ["no project", { surfmonkeyVersion: "1.0.0" }, /projectId/],
        ["a v prefix", { ...base, surfmonkeyVersion: "v1.0.0" }, /without a v prefix/],
        ["neither a version nor an image", { projectId: "my-project" }, /Set surfmonkeyVersion/],
        ["no slots", { ...base, slots: "0" }, /slots/],
        ["half a slot", { ...base, slots: "1.5" }, /slots/],
        ["a minimum above the maximum", { ...base, minInstances: "5", maxInstances: "2" }, /minInstances/],
        ["a negative minimum", { ...base, minInstances: "-1" }, /minInstances/],
        ["no instances at all", { ...base, minInstances: "0", maxInstances: "0" }, /maxInstances/],
        ["a request timeout above an hour", { ...base, requestTimeoutSeconds: "7200" }, /requestTimeoutSeconds/],
        ["a setting that is not Surfmonkey's", { ...base, extraEnvironment: JSON.stringify({ PATH: "/" }) }, /starts with SURFMONKEY_/],
        ["a second API key", { ...base, extraEnvironment: JSON.stringify({ SURFMONKEY_SECURITY_API_KEYS: "x" }) }, /set by this example/],
        ["another port", { ...base, extraEnvironment: JSON.stringify({ SURFMONKEY_SERVER_PORT: "8080" }) }, /set by this example/],
    ];
    for (const [what, config, message] of refused) {
        it(`refuses ${what}`, async () => {
            await assert.rejects(stack(config), message);
        });
    }
});
