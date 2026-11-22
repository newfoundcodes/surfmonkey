import * as pulumi from "@pulumi/pulumi";

// What the stack configuration says, checked the way the Terraform example's
// variables are (deploy/terraform/aws-ec2/variables.tf).
export interface Settings {
    name: string;
    port: number;
    slots: number;
    architecture: "amd64" | "arm64";
    instanceType: string;
    rootVolumeGb: number;
    amiId: string;
    surfmonkeyVersion: string;
    packageSha256: string;
    enableSsm: boolean;
    associatePublicIp: boolean;
    vpcId?: string;
    subnetId?: string;
    allowedCidrs: string[];
    extraEnvironment: Record<string, string>;
    apiKey?: pulumi.Output<string>;
}

export function readSettings(config: pulumi.Config): Settings {
    const architecture = config.get("architecture") ?? "amd64";
    const surfmonkeyVersion = config.get("surfmonkeyVersion") ?? "";
    const packageSha256 = config.get("packageSha256") ?? "";
    const amiId = config.get("amiId") ?? "";
    const allowedCidrs = config.requireObject<string[]>("allowedCidrs");
    const extraEnvironment = config.getObject<Record<string, string>>("extraEnvironment") ?? {};
    const slots = config.getNumber("slots") ?? 6;

    if (allowedCidrs.length === 0 || !allowedCidrs.every((c) => /^\d{1,3}(\.\d{1,3}){3}\/\d{1,2}$/.test(c))) {
        throw new Error("allowedCidrs needs at least one CIDR block, such as 203.0.113.0/24.");
    }
    if (surfmonkeyVersion !== "" && !/^\d+\.\d+\.\d+(-[0-9A-Za-z.]+)?$/.test(surfmonkeyVersion)) {
        throw new Error("surfmonkeyVersion looks like 1.2.3 or 1.2.3-rc.1, without a v prefix.");
    }
    if (packageSha256 !== "" && !/^[0-9a-f]{64}$/.test(packageSha256)) {
        throw new Error("packageSha256 is 64 lowercase hexadecimal digits.");
    }
    if (architecture !== "amd64" && architecture !== "arm64") {
        throw new Error("architecture is amd64 or arm64.");
    }
    if (!Number.isInteger(slots) || slots < 1) {
        throw new Error("slots is a whole number of at least 1.");
    }
    for (const [k, v] of Object.entries(extraEnvironment)) {
        if (!/^SURFMONKEY_[A-Z0-9_]+$/.test(k)) {
            throw new Error("Every name in extraEnvironment starts with SURFMONKEY_ and uses capitals, digits and underscores.");
        }
        if (/[\n\r"\\]/.test(v)) {
            throw new Error("A value in extraEnvironment holds no line break, double quote or backslash: it ends up in a systemd environment file.");
        }
    }
    if (amiId === "" && surfmonkeyVersion === "") {
        throw new Error("Set surfmonkeyVersion (the release to install), or amiId (an image that already has Surfmonkey).");
    }

    return {
        name: config.get("name") ?? "surfmonkey",
        port: config.getNumber("port") ?? 9876,
        slots,
        architecture,
        instanceType: config.get("instanceType") ?? "t3.large",
        rootVolumeGb: config.getNumber("rootVolumeGb") ?? 30,
        amiId,
        surfmonkeyVersion,
        packageSha256,
        enableSsm: config.getBoolean("enableSsm") ?? true,
        associatePublicIp: config.getBoolean("associatePublicIp") ?? true,
        vpcId: config.get("vpcId"),
        subnetId: config.get("subnetId"),
        allowedCidrs,
        extraEnvironment,
        apiKey: config.getSecret("apiKey"),
    };
}
