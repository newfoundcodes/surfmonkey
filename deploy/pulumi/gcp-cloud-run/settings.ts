import * as pulumi from "@pulumi/pulumi";

// What the stack configuration says, checked the way the Terraform example's
// variables are (deploy/terraform/gcp-cloud-run/variables.tf).
export interface Settings {
    projectId: string;
    region: string;
    name: string;
    surfmonkeyVersion: string;
    image: string;
    proxyGhcrInArtifactRegistry: boolean;
    allowUnauthenticated: boolean;
    cpu: string;
    memory: string;
    slots: number;
    minInstances: number;
    maxInstances: number;
    requestTimeoutSeconds: number;
    apiKey?: pulumi.Output<string>;
    extraEnvironment: Record<string, string>;
    enableApis: boolean;
    deletionProtection: boolean;
    labels: Record<string, string>;
}

// The example sets these itself, and the service would stop answering, or
// Cloud Run would refuse the duplicate, if extraEnvironment set them too.
const reserved = ["SURFMONKEY_SECURITY_API_KEYS", "SURFMONKEY_SERVER_HOST", "SURFMONKEY_SERVER_PORT"];

export function readSettings(config: pulumi.Config): Settings {
    const surfmonkeyVersion = config.get("surfmonkeyVersion") ?? "";
    const image = config.get("image") ?? "";
    const slots = config.getNumber("slots") ?? 4;
    const minInstances = config.getNumber("minInstances") ?? 1;
    const maxInstances = config.getNumber("maxInstances") ?? 3;
    const requestTimeoutSeconds = config.getNumber("requestTimeoutSeconds") ?? 330;
    const extraEnvironment = config.getObject<Record<string, string>>("extraEnvironment") ?? {};

    if (surfmonkeyVersion !== "" && !/^\d+\.\d+\.\d+(-[0-9A-Za-z.]+)?$/.test(surfmonkeyVersion)) {
        throw new Error("surfmonkeyVersion looks like 1.2.3 or 1.2.3-rc.1, without a v prefix.");
    }
    if (image === "" && surfmonkeyVersion === "") {
        throw new Error("Set surfmonkeyVersion (the image tag to run), or image (a complete image reference).");
    }
    if (!Number.isInteger(slots) || slots < 1) {
        throw new Error("slots is a whole number of at least 1.");
    }
    if (!Number.isInteger(minInstances) || minInstances < 0 || !Number.isInteger(maxInstances) || maxInstances < 1 || minInstances > maxInstances) {
        throw new Error("minInstances is a whole number from 0 up to maxInstances, and maxInstances is a whole number of at least 1.");
    }
    if (!Number.isInteger(requestTimeoutSeconds) || requestTimeoutSeconds < 1 || requestTimeoutSeconds > 3600) {
        throw new Error("requestTimeoutSeconds is a whole number from 1 to 3600, the longest request Cloud Run allows.");
    }
    for (const name of Object.keys(extraEnvironment)) {
        if (!/^SURFMONKEY_[A-Z0-9_]+$/.test(name)) {
            throw new Error("Every name in extraEnvironment starts with SURFMONKEY_ and uses capitals, digits and underscores.");
        }
        if (reserved.includes(name)) {
            throw new Error(`${name} is set by this example: use apiKey for the key; the service listens on 0.0.0.0:9876 on Cloud Run.`);
        }
    }

    return {
        projectId: config.require("projectId"),
        region: config.get("region") ?? "us-central1",
        name: config.get("name") ?? "surfmonkey",
        surfmonkeyVersion,
        image,
        proxyGhcrInArtifactRegistry: config.getBoolean("proxyGhcrInArtifactRegistry") ?? false,
        allowUnauthenticated: config.getBoolean("allowUnauthenticated") ?? false,
        cpu: config.get("cpu") ?? "2",
        memory: config.get("memory") ?? "4Gi",
        slots,
        minInstances,
        maxInstances,
        requestTimeoutSeconds,
        apiKey: config.getSecret("apiKey"),
        extraEnvironment,
        enableApis: config.getBoolean("enableApis") ?? true,
        deletionProtection: config.getBoolean("deletionProtection") ?? false,
        labels: config.getObject<Record<string, string>>("labels") ?? {},
    };
}
