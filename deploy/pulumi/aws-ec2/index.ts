import * as pulumi from "@pulumi/pulumi";
import { build } from "./program";
import { readSettings } from "./settings";

const surfmonkey = build(readSettings(new pulumi.Config()));

export const instanceId = surfmonkey.instance.id;
export const url = surfmonkey.url;
// pulumi stack output apiKey --show-secrets
export const apiKey = pulumi.secret(surfmonkey.apiKey);
