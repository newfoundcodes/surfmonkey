import * as assert from "node:assert";
import * as pulumi from "@pulumi/pulumi";
import { parse } from "yaml";
import { build } from "../program";
import { readSettings, Settings } from "../settings";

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
                    name: args.inputs.name ?? `${args.inputs.namePrefix ?? ""}${args.name}`,
                    result: "AbCdEfGhIjKlMnOpQrStUvWxYz0123456789abcd",
                    publicIp: "198.51.100.10",
                    privateIp: "10.0.0.10",
                },
            };
        },
        call: (args: pulumi.runtime.MockCallArgs) => {
            if (args.token === "aws:ec2/getAmi:getAmi") {
                return { id: "ami-ubuntu2404", ...args.inputs };
            }
            return args.inputs;
        },
    }, "surfmonkey-aws-ec2", "test", false);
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
        Object.entries(config).map(([k, v]) => [`surfmonkey-aws-ec2:${k}`, v]),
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

const base = {
    allowedCidrs: JSON.stringify(["203.0.113.0/24", "198.51.100.7/32"]),
    surfmonkeyVersion: "1.0.0",
};

describe("the Surfmonkey AWS program", () => {
    it("runs the package on Canonical's Ubuntu 24.04 behind a locked-down security group", async () => {
        const result = await stack(base);
        const instance = one("aws:ec2/instance:Instance");
        assert.strictEqual(await resolved(instance.ami), "ami-ubuntu2404");
        assert.strictEqual(instance.instanceType, "t3.large");
        assert.deepStrictEqual(instance.metadataOptions, { httpEndpoint: "enabled", httpTokens: "required", httpPutResponseHopLimit: 1 });
        assert.strictEqual(instance.rootBlockDevice.encrypted, true);
        assert.strictEqual(instance.userDataReplaceOnChange, true);

        const ingress = of("aws:vpc/securityGroupIngressRule:SecurityGroupIngressRule");
        assert.deepStrictEqual(ingress.map((r) => r.inputs.cidrIpv4).sort(), ["198.51.100.7/32", "203.0.113.0/24"]);
        assert.ok(ingress.every((r) => r.inputs.fromPort === 9876 && r.inputs.toPort === 9876 && r.inputs.ipProtocol === "tcp"));
        assert.strictEqual(of("aws:vpc/securityGroupEgressRule:SecurityGroupEgressRule").length, 1);

        assert.strictEqual(await resolved(result.url), "http://198.51.100.10:9876");
    });

    it("writes a cloud-config with the key, the settings and the checksum check", async () => {
        const result = await stack({ ...base, packageSha256: "a".repeat(64), extraEnvironment: JSON.stringify({ SURFMONKEY_SESSIONS_MAX: "32" }) });
        const doc = parse(plain(await resolved(one("aws:ec2/instance:Instance").userData)));
        const files = Object.fromEntries(doc.write_files.map((f: any) => [f.path, f]));
        assert.strictEqual(files["/etc/surfmonkey/cloud.env"].permissions, "0600");
        const env = Object.fromEntries(
            files["/etc/surfmonkey/cloud.env"].content.trim().split("\n").map((l: string) => l.split(/=(.*)/s).slice(0, 2)),
        );
        const key = await resolved(result.apiKey);
        assert.strictEqual(env.SURFMONKEY_SECURITY_API_KEYS, key);
        assert.match(key, /^[A-Za-z0-9]{40}$/);
        assert.strictEqual(env.SURFMONKEY_SERVER_HOST, "0.0.0.0");
        assert.strictEqual(env.SURFMONKEY_SESSIONS_MAX, "32");
        assert.match(files["/etc/systemd/system/surfmonkey.service.d/10-cloud.conf"].content, /EnvironmentFile=\/etc\/surfmonkey\/cloud\.env/);
        assert.match(doc.runcmd[0], /surfmonkey_1\.0\.0-1_amd64\.deb/);
        assert.match(doc.runcmd[0], new RegExp(`${"a".repeat(64)}  /tmp/surfmonkey.deb`));
    });

    it("uses the key it is given instead of a generated one", async () => {
        const result = await stack({ ...base, apiKey: "my-own-key" });
        assert.strictEqual(await resolved(result.apiKey), "my-own-key");
        assert.match(plain(await resolved(one("aws:ec2/instance:Instance").userData)), /SURFMONKEY_SECURITY_API_KEYS=my-own-key/);
    });

    it("leaves out the checksum line when none is given and uses the arm64 package on request", async () => {
        await stack({ ...base, architecture: "arm64", instanceType: "t4g.large" });
        const doc = parse(plain(await resolved(one("aws:ec2/instance:Instance").userData)));
        assert.doesNotMatch(doc.runcmd[0], /sha256sum/);
        assert.match(doc.runcmd[0], /surfmonkey_1\.0\.0-1_arm64\.deb/);
    });

    it("does not look an image up when amiId is given, and needs no version then", async () => {
        await stack({ allowedCidrs: base.allowedCidrs, amiId: "ami-0123456789abcdef0" });
        assert.strictEqual(await resolved(one("aws:ec2/instance:Instance").ami), "ami-0123456789abcdef0");
    });

    it("gives the instance Session Manager access only when asked to", async () => {
        await stack(base);
        assert.strictEqual(one("aws:iam/rolePolicyAttachment:RolePolicyAttachment").policyArn, "arn:aws:iam::aws:policy/AmazonSSMManagedInstanceCore");
        assert.ok(one("aws:ec2/instance:Instance").iamInstanceProfile);
        await stack({ ...base, enableSsm: "false" });
        assert.strictEqual(created.filter((r) => r.type.startsWith("aws:iam/")).length, 0);
        assert.strictEqual(one("aws:ec2/instance:Instance").iamInstanceProfile, undefined);
    });

    const refused: [string, Record<string, string>, RegExp][] = [
        ["no CIDR", { ...base, allowedCidrs: "[]" }, /allowedCidrs/],
        ["a CIDR that is not one", { ...base, allowedCidrs: JSON.stringify(["everyone"]) }, /allowedCidrs/],
        ["a v prefix", { ...base, surfmonkeyVersion: "v1.0.0" }, /without a v prefix/],
        ["a bad checksum", { ...base, packageSha256: "xyz" }, /64 lowercase/],
        ["an unknown architecture", { ...base, architecture: "x86" }, /amd64 or arm64/],
        ["no slots", { ...base, slots: "0" }, /slots/],
        ["a setting that is not Surfmonkey's", { ...base, extraEnvironment: JSON.stringify({ PATH: "/" }) }, /starts with SURFMONKEY_/],
        ["a value with a line break", { ...base, extraEnvironment: JSON.stringify({ SURFMONKEY_SERVER_PUBLIC_URL: "a\nb" }) }, /line break/],
        ["neither a version nor an image", { allowedCidrs: base.allowedCidrs }, /Set surfmonkeyVersion/],
    ];
    for (const [what, config, message] of refused) {
        it(`refuses ${what}`, async () => {
            await assert.rejects(stack(config), message);
        });
    }
});

// Keeps the type checker honest about what the tests read.
export type _ = Settings;
