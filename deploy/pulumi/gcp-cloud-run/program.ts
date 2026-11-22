import * as gcp from "@pulumi/gcp";
import * as pulumi from "@pulumi/pulumi";
import * as random from "@pulumi/random";
import { Settings } from "./settings";

const port = 9876;

// Everything the stack creates. index.ts calls it with the stack's
// configuration; the tests call it with their own.
export function build(s: Settings) {
    const image = s.image !== "" ? s.image
        : s.proxyGhcrInArtifactRegistry
            ? `${s.region}-docker.pkg.dev/${s.projectId}/${s.name}-ghcr/newfoundcodes/surfmonkey:${s.surfmonkeyVersion}`
            : `ghcr.io/newfoundcodes/surfmonkey:${s.surfmonkeyVersion}`;

    // The settings that differ from the image's own configuration. The image
    // already listens on 0.0.0.0:9876, logs JSON to stdout and keeps its
    // sandbox fallback (the platform decides whether Chromium's sandbox can
    // start; GET /api/v1/system/info says which one happened).
    const environment: Record<string, string> = {
        SURFMONKEY_SECURITY_MAX_CONCURRENT_REQUESTS: String(s.slots),
        // Cloud Run does not allow a volume under /dev, so /dev/shm stays as the
        // platform made it. Chromium keeps its buffers in /tmp instead, which on
        // Cloud Run is memory too (it counts against the instance's memory), and
        // the guard that watches the free space of /dev/shm has nothing to do.
        SURFMONKEY_BROWSER_ARGS: "--disable-dev-shm-usage",
        SURFMONKEY_LIMITS_GUARDS_MIN_FREE_SHM_BYTES: "0",
        // Cloud Run sends SIGTERM and kills the instance 10 seconds later, while
        // the server waits up to 20 seconds by default for requests to finish:
        // finish the shutdown (browsers included) inside the grace period.
        SURFMONKEY_SERVER_SHUTDOWN_TIMEOUT: "8s",
        ...s.extraEnvironment,
    };

    const generatedKey = new random.RandomPassword("api-key", { length: 40, special: false });
    const apiKey = s.apiKey ?? generatedKey.result;

    const apis = (s.enableApis ? ["run", "secretmanager", "artifactregistry"] : []).map((api) =>
        new gcp.projects.Service(`api-${api}`, {
            project: s.projectId,
            service: `${api}.googleapis.com`,
            disableOnDestroy: false,
        }));

    const secret = new gcp.secretmanager.Secret("api-key", {
        project: s.projectId,
        secretId: `${s.name}-api-key`,
        labels: s.labels,
        replication: { auto: {} },
    }, { dependsOn: apis });

    const secretVersion = new gcp.secretmanager.SecretVersion("api-key", {
        secret: secret.id,
        secretData: apiKey,
    });

    const account = new gcp.serviceaccount.Account("run", {
        project: s.projectId,
        accountId: s.name,
        displayName: "Surfmonkey on Cloud Run",
    });

    const secretAccess = new gcp.secretmanager.SecretIamMember("run", {
        project: s.projectId,
        secretId: secret.id,
        role: "roles/secretmanager.secretAccessor",
        member: pulumi.interpolate`serviceAccount:${account.email}`,
    });

    // Cloud Run pulls public ghcr.io images itself and caches them for an hour. A
    // remote repository keeps a copy in Artifact Registry, which Google
    // recommends for production.
    const repository = s.proxyGhcrInArtifactRegistry && s.image === ""
        ? new gcp.artifactregistry.Repository("ghcr", {
            project: s.projectId,
            repositoryId: `${s.name}-ghcr`,
            location: s.region,
            format: "DOCKER",
            mode: "REMOTE_REPOSITORY",
            description: "ghcr.io, for Surfmonkey",
            labels: s.labels,
            remoteRepositoryConfig: {
                dockerRepository: { customRepository: { uri: "https://ghcr.io" } },
            },
        }, { dependsOn: apis })
        : undefined;

    const service = new gcp.cloudrunv2.Service("surfmonkey", {
        project: s.projectId,
        name: s.name,
        location: s.region,
        ingress: "INGRESS_TRAFFIC_ALL",
        deletionProtection: s.deletionProtection,
        labels: s.labels,
        template: {
            serviceAccount: account.email,
            timeout: `${s.requestTimeoutSeconds}s`,
            // The second generation runs a full Linux kernel, which Chromium needs.
            executionEnvironment: "EXECUTION_ENVIRONMENT_GEN2",
            // One request per browser slot, no more.
            maxInstanceRequestConcurrency: s.slots,
            // Best effort: sends a client that keeps cookies back to the instance
            // that holds its session.
            sessionAffinity: true,
            scaling: { minInstanceCount: s.minInstances, maxInstanceCount: s.maxInstances },
            containers: [{
                image,
                ports: { containerPort: port },
                resources: {
                    limits: { cpu: s.cpu, memory: s.memory },
                    // Keep the CPU between requests: the browser pool, job callbacks
                    // and session timers work in the background. false is "CPU
                    // always allocated" in the console (billing per instance, not per
                    // request).
                    cpuIdle: false,
                    startupCpuBoost: true,
                },
                envs: [
                    {
                        name: "SURFMONKEY_SECURITY_API_KEYS",
                        valueSource: { secretKeyRef: { secret: secret.secretId, version: secretVersion.version } },
                    },
                    ...Object.entries(environment).map(([name, value]) => ({ name, value })),
                ],
                // /readyz needs a healthy browser: an instance that cannot render never
                // gets traffic. /livez only restarts a process that has hung.
                startupProbe: {
                    httpGet: { path: "/readyz", port },
                    periodSeconds: 5,
                    timeoutSeconds: 3,
                    failureThreshold: 24,
                },
                livenessProbe: {
                    httpGet: { path: "/livez", port },
                    periodSeconds: 30,
                    timeoutSeconds: 5,
                    failureThreshold: 3,
                },
            }],
        },
    }, { dependsOn: [...apis, secretAccess, ...(repository ? [repository] : [])] });

    const invoker = s.allowUnauthenticated
        ? new gcp.cloudrunv2.ServiceIamMember("public", {
            project: s.projectId,
            location: s.region,
            name: service.name,
            role: "roles/run.invoker",
            member: "allUsers",
        })
        : undefined;

    return { apis, secret, secretVersion, account, secretAccess, repository, service, invoker, generatedKey, apiKey, image };
}
