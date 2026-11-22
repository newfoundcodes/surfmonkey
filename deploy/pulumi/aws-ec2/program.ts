import * as aws from "@pulumi/aws";
import * as pulumi from "@pulumi/pulumi";
import * as random from "@pulumi/random";
import { cloudInit } from "./cloud-init";
import { Settings } from "./settings";

// Everything the stack creates. index.ts calls it with the stack's
// configuration; the tests call it with their own.
export function build(s: Settings) {
    const packageUrl = `https://github.com/newfoundcodes/surfmonkey/releases/download/v${s.surfmonkeyVersion}/surfmonkey_${s.surfmonkeyVersion}-1_${s.architecture}.deb`;

    const generatedKey = new random.RandomPassword("api-key", { length: 40, special: false });
    const apiKey = s.apiKey ?? generatedKey.result;

    // Canonical's current Ubuntu 24.04 (Noble) image; the package installs on it
    // at first boot. Not looked up when amiId names an image that has Surfmonkey.
    const ami: pulumi.Input<string> = s.amiId !== "" ? s.amiId : aws.ec2.getAmiOutput({
        mostRecent: true,
        owners: ["099720109477"], // Canonical
        filters: [
            { name: "name", values: [`ubuntu/images/hvm-ssd-gp3/ubuntu-noble-24.04-${s.architecture}-server-*`] },
            { name: "virtualization-type", values: ["hvm"] },
        ],
    }).id;

    const securityGroup = new aws.ec2.SecurityGroup("surfmonkey", {
        namePrefix: `${s.name}-`,
        description: "Surfmonkey API",
        vpcId: s.vpcId,
    });

    const ingress = s.allowedCidrs.map((cidr, i) => new aws.vpc.SecurityGroupIngressRule(`api-${i}`, {
        securityGroupId: securityGroup.id,
        description: "Surfmonkey API",
        ipProtocol: "tcp",
        fromPort: s.port,
        toPort: s.port,
        cidrIpv4: cidr,
    }));

    // The browser fetches pages and the package comes from GitHub: all outbound
    // traffic is allowed. Narrow it with the URL policy and a proxy when the
    // pages are not yours.
    const egress = new aws.vpc.SecurityGroupEgressRule("all", {
        securityGroupId: securityGroup.id,
        description: "Everything out",
        ipProtocol: "-1",
        cidrIpv4: "0.0.0.0/0",
    });

    // Session Manager gives a shell without an SSH key or an open port 22.
    let role: aws.iam.Role | undefined;
    let attachment: aws.iam.RolePolicyAttachment | undefined;
    let profile: aws.iam.InstanceProfile | undefined;
    if (s.enableSsm) {
        role = new aws.iam.Role("instance", {
            namePrefix: `${s.name}-`,
            assumeRolePolicy: JSON.stringify({
                Version: "2012-10-17",
                Statement: [{
                    Effect: "Allow",
                    Action: "sts:AssumeRole",
                    Principal: { Service: "ec2.amazonaws.com" },
                }],
            }),
        });
        attachment = new aws.iam.RolePolicyAttachment("ssm", {
            role: role.name,
            policyArn: "arn:aws:iam::aws:policy/AmazonSSMManagedInstanceCore",
        });
        profile = new aws.iam.InstanceProfile("instance", {
            namePrefix: `${s.name}-`,
            role: role.name,
        });
    }

    const userData = pulumi.output(apiKey).apply((key) => cloudInit({
        environment: {
            SURFMONKEY_SERVER_HOST: "0.0.0.0",
            SURFMONKEY_SERVER_PORT: String(s.port),
            SURFMONKEY_SECURITY_API_KEYS: key,
            SURFMONKEY_SECURITY_MAX_CONCURRENT_REQUESTS: String(s.slots),
            SURFMONKEY_LOGGING_FORMAT: "json",
            ...s.extraEnvironment,
        },
        packageUrl,
        packageSha256: s.packageSha256,
    }));

    const instance = new aws.ec2.Instance("surfmonkey", {
        ami,
        instanceType: s.instanceType,
        subnetId: s.subnetId,
        vpcSecurityGroupIds: [securityGroup.id],
        iamInstanceProfile: profile?.name,
        associatePublicIpAddress: s.associatePublicIp,
        userData,
        userDataReplaceOnChange: true,
        // IMDSv2 only, and one hop: a page the browser renders cannot reach the
        // instance's credentials through the metadata service.
        metadataOptions: {
            httpEndpoint: "enabled",
            httpTokens: "required",
            httpPutResponseHopLimit: 1,
        },
        rootBlockDevice: {
            volumeType: "gp3",
            volumeSize: s.rootVolumeGb,
            encrypted: true,
        },
        tags: { Name: s.name },
    });

    // No TLS on it: put a load balancer or a reverse proxy in front for
    // anything but a private network.
    const url = pulumi.interpolate`http://${pulumi.all([instance.publicIp, instance.privateIp]).apply(([pub, priv]) => pub || priv)}:${s.port}`;

    return { instance, securityGroup, ingress, egress, role, attachment, profile, generatedKey, apiKey, url };
}
