{{/*
Name of the chart, truncated to a DNS label.
*/}}
{{- define "surfmonkey.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{/*
Fully qualified name of the release's resources.
*/}}
{{- define "surfmonkey.fullname" -}}
{{- if .Values.fullnameOverride -}}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- $name := default .Chart.Name .Values.nameOverride -}}
{{- if contains $name .Release.Name -}}
{{- .Release.Name | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- printf "%s-%s" .Release.Name $name | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}
{{- end -}}

{{- define "surfmonkey.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "surfmonkey.selectorLabels" -}}
app.kubernetes.io/name: {{ include "surfmonkey.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{- define "surfmonkey.labels" -}}
helm.sh/chart: {{ include "surfmonkey.chart" . }}
{{ include "surfmonkey.selectorLabels" . }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end -}}

{{/*
Labels of the test pod. It must not carry the selector labels: the Service
would route to it and the NetworkPolicy would select it.
*/}}
{{- define "surfmonkey.testSelectorLabels" -}}
app.kubernetes.io/name: {{ include "surfmonkey.name" . }}-test
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{- define "surfmonkey.testLabels" -}}
helm.sh/chart: {{ include "surfmonkey.chart" . }}
{{ include "surfmonkey.testSelectorLabels" . }}
app.kubernetes.io/component: test
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end -}}

{{- define "surfmonkey.serviceAccountName" -}}
{{- if .Values.serviceAccount.create -}}
{{- default (include "surfmonkey.fullname" .) .Values.serviceAccount.name -}}
{{- else -}}
{{- default "default" .Values.serviceAccount.name -}}
{{- end -}}
{{- end -}}

{{/*
The image reference: repository:tag, or repository@digest when a digest is
pinned. The tag defaults to the appVersion and gets the "-distroless" suffix
for that variant.
*/}}
{{- define "surfmonkey.image" -}}
{{- if .Values.image.digest -}}
{{- printf "%s@%s" .Values.image.repository .Values.image.digest -}}
{{- else -}}
{{- $tag := default .Chart.AppVersion .Values.image.tag -}}
{{- if eq .Values.image.variant "distroless" -}}
{{- $tag = printf "%s-distroless" $tag -}}
{{- end -}}
{{- printf "%s:%s" .Values.image.repository $tag -}}
{{- end -}}
{{- end -}}

{{/*
The user the image runs as: 10001 for the Debian image, 65532 for distroless.
Never root.
*/}}
{{- define "surfmonkey.runAsUser" -}}
{{- default (ternary 65532 10001 (eq .Values.image.variant "distroless")) .Values.podSecurity.runAsUser -}}
{{- end -}}

{{/*
The pod level security context, shared by the Deployment and the test pods.
*/}}
{{- define "surfmonkey.podSecurityContext" -}}
runAsNonRoot: true
runAsUser: {{ include "surfmonkey.runAsUser" . }}
runAsGroup: {{ default (include "surfmonkey.runAsUser" . | int) .Values.podSecurity.runAsGroup }}
fsGroup: {{ default (include "surfmonkey.runAsUser" . | int) .Values.podSecurity.fsGroup }}
fsGroupChangePolicy: OnRootMismatch
seccompProfile:
  type: {{ .Values.podSecurity.seccomp.type }}
  {{- if eq .Values.podSecurity.seccomp.type "Localhost" }}
  localhostProfile: {{ .Values.podSecurity.seccomp.localhostProfile }}
  {{- end }}
{{- end -}}

{{/*
The container level security context.
*/}}
{{- define "surfmonkey.containerSecurityContext" -}}
allowPrivilegeEscalation: false
readOnlyRootFilesystem: {{ .Values.podSecurity.readOnlyRootFilesystem }}
runAsNonRoot: true
capabilities:
  drop: ["ALL"]
{{- end -}}

{{/*
Where the API keys come from, as JSON: whether each secret exists, the name of
the Secret and the entry that holds each of them. The chart creates the Secret
unless keys.existingSecret names one.
*/}}
{{- define "surfmonkey.keys" -}}
{{- $v := .Values.keys -}}
{{- $out := dict "managed" (not $v.existingSecret) -}}
{{- if $v.existingSecret -}}
{{- $_ := set $out "secretName" $v.existingSecret -}}
{{- $_ := set $out "apiKeysEntry" $v.secretKeys.apiKeys -}}
{{- $_ := set $out "adminKeysEntry" $v.secretKeys.adminKeys -}}
{{- $_ := set $out "tokenSecretEntry" $v.secretKeys.tokenSecret -}}
{{- $_ := set $out "apiKeys" (ne (toString $v.secretKeys.apiKeys) "") -}}
{{- $_ := set $out "adminKeys" (ne (toString $v.secretKeys.adminKeys) "") -}}
{{- $_ := set $out "tokenSecret" (ne (toString $v.secretKeys.tokenSecret) "") -}}
{{- else -}}
{{- $_ := set $out "secretName" (printf "%s-keys" (include "surfmonkey.fullname" .)) -}}
{{- $_ := set $out "apiKeysEntry" "api-keys" -}}
{{- $_ := set $out "adminKeysEntry" "admin-keys" -}}
{{- $_ := set $out "tokenSecretEntry" "token-secret" -}}
{{- $_ := set $out "apiKeys" (or $v.generate (gt (len $v.apiKeys) 0)) -}}
{{- $_ := set $out "adminKeys" (or $v.generate (gt (len $v.adminKeys) 0)) -}}
{{- $_ := set $out "tokenSecret" (or $v.generate (ne (toString $v.tokenSecret) "")) -}}
{{- end -}}
{{- $out | toJson -}}
{{- end -}}

{{/*
The server configuration: the chart's config values with the slots, the public
URL and the sandbox mode written into them.
*/}}
{{- define "surfmonkey.config" -}}
{{- $cfg := deepCopy .Values.config -}}
{{- $server := default (dict) (get $cfg "server") -}}
{{- if .Values.publicUrl -}}
{{- $_ := set $server "publicUrl" .Values.publicUrl -}}
{{- end -}}
{{- $_ := set $cfg "server" $server -}}
{{- $security := default (dict) (get $cfg "security") -}}
{{- $_ := set $security "maxConcurrentRequests" (int .Values.slots) -}}
{{- $_ := set $cfg "security" $security -}}
{{- $browser := default (dict) (get $cfg "browser") -}}
{{- if eq .Values.sandbox.mode "disabled" -}}
{{- $_ := set $browser "noSandbox" true -}}
{{- $_ := set $browser "sandboxFallback" false -}}
{{- else -}}
{{- $_ := set $browser "noSandbox" false -}}
{{- $_ := set $browser "sandboxFallback" (ne .Values.sandbox.mode "required") -}}
{{- end -}}
{{- $_ := set $cfg "browser" $browser -}}
{{- toYaml $cfg -}}
{{- end -}}

{{/*
The port the server listens on.
*/}}
{{- define "surfmonkey.port" -}}
{{- dig "server" "port" 9876 .Values.config | int -}}
{{- end -}}

{{/*
Replicas the Deployment runs at the start.
*/}}
{{- define "surfmonkey.replicas" -}}
{{- if .Values.autoscaling.enabled -}}{{- .Values.autoscaling.minReplicas -}}{{- else -}}{{- .Values.replicaCount -}}{{- end -}}
{{- end -}}

{{/*
Refuses combinations that cannot work, with the reason, before anything is
rendered.
*/}}
{{- define "surfmonkey.validate" -}}
{{- /* Settings the chart writes from their own values must not be set twice. */ -}}
{{- $cfgSlots := dig "security" "maxConcurrentRequests" nil .Values.config -}}
{{- if and (not (kindIs "invalid" $cfgSlots)) (ne (int $cfgSlots) (int .Values.slots)) -}}
{{- fail (printf "config.security.maxConcurrentRequests (%d) and slots (%d) disagree: set slots, the chart writes it into the configuration" (int $cfgSlots) (int .Values.slots)) -}}
{{- end -}}
{{- $cfgURL := dig "server" "publicUrl" "" .Values.config -}}
{{- if and $cfgURL .Values.publicUrl (ne $cfgURL .Values.publicUrl) -}}
{{- fail (printf "config.server.publicUrl (%s) and publicUrl (%s) disagree: set publicUrl only" $cfgURL .Values.publicUrl) -}}
{{- end -}}
{{- range $key := list "noSandbox" "sandboxFallback" -}}
{{- if not (kindIs "invalid" (dig "browser" $key nil $.Values.config)) -}}
{{- fail (printf "config.browser.%s is set by sandbox.mode: remove it and choose fallback, required or disabled" $key) -}}
{{- end -}}
{{- end -}}
{{- if and (eq .Values.sandbox.mode "required") (eq .Values.podSecurity.seccomp.type "RuntimeDefault") -}}
{{- fail "sandbox.mode=required needs user namespaces, which the RuntimeDefault seccomp profile blocks: set podSecurity.seccomp.type to Localhost (install packaging/docker/seccomp.json on the nodes) or Unconfined, or use sandbox.mode=fallback or disabled" -}}
{{- end -}}
{{- if and .Values.persistence.enabled (not .Values.persistence.existingClaim) (has "ReadWriteOnce" .Values.persistence.accessModes) (not (has "ReadWriteMany" .Values.persistence.accessModes)) -}}
{{- if or (gt (int .Values.replicaCount) 1) (and .Values.autoscaling.enabled (gt (int .Values.autoscaling.maxReplicas) 1)) -}}
{{- fail "persistence with a ReadWriteOnce volume serves one replica: set replicaCount to 1 and autoscaling.enabled to false, give persistence.accessModes ReadWriteMany, or drop persistence and share jobs through config.jobs.queue.backend=redis" -}}
{{- end -}}
{{- end -}}
{{- if .Values.autoscaling.enabled -}}
{{- if not (or .Values.autoscaling.cpu.enabled .Values.autoscaling.slots.enabled .Values.autoscaling.metrics) -}}
{{- fail "autoscaling.enabled needs at least one metric: autoscaling.cpu.enabled, autoscaling.slots.enabled or autoscaling.metrics" -}}
{{- end -}}
{{- if lt (int .Values.autoscaling.maxReplicas) (int .Values.autoscaling.minReplicas) -}}
{{- fail "autoscaling.maxReplicas is below autoscaling.minReplicas" -}}
{{- end -}}
{{- if and .Values.autoscaling.slots.enabled (gt (int .Values.autoscaling.slots.targetAverage) (int .Values.slots)) -}}
{{- fail (printf "autoscaling.slots.targetAverage (%d) is above the %d slots of a pod, so the metric could never trigger a scale-up" (int .Values.autoscaling.slots.targetAverage) (int .Values.slots)) -}}
{{- end -}}
{{- end -}}
{{- end -}}
