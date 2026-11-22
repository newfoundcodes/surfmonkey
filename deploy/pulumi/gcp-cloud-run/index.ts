import * as pulumi from "@pulumi/pulumi";
import { build } from "./program";
import { readSettings } from "./settings";

const surfmonkey = build(readSettings(new pulumi.Config()));

// HTTPS, terminated by Cloud Run.
export const url = surfmonkey.service.uri;
export const image = surfmonkey.image;
// gcloud secrets versions access latest --secret <apiKeySecret>
export const apiKeySecret = surfmonkey.secret.secretId;
// pulumi stack output apiKey --show-secrets
// Send it as X-API-Key: while Cloud Run checks IAM (the default), it takes the
// Authorization header for the Google identity token.
export const apiKey = pulumi.secret(surfmonkey.apiKey);
