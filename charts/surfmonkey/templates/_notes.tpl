{{- define "surfmonkey.notes" -}}
{{- $k := include "surfmonkey.keys" . | fromJson -}}
Surfmonkey {{ .Chart.AppVersion }} is installed as "{{ .Release.Name }}" in namespace "{{ .Release.Namespace }}":
{{ include "surfmonkey.replicas" . }} pod(s), {{ .Values.slots }} browser slot(s) each.

1. Wait for the pods:

     kubectl --namespace {{ .Release.Namespace }} rollout status deployment/{{ include "surfmonkey.fullname" . }}

2. Reach the API:
{{- if .Values.ingress.enabled }}
{{- range .Values.ingress.hosts }}

     http{{ if $.Values.ingress.tls }}s{{ end }}://{{ .host }}{{ (index .paths 0).path }}
{{- end }}
{{- else if eq .Values.service.type "LoadBalancer" }}

     kubectl --namespace {{ .Release.Namespace }} get service {{ include "surfmonkey.fullname" . }} --watch    # wait for EXTERNAL-IP
{{- else if eq .Values.service.type "NodePort" }}

     kubectl --namespace {{ .Release.Namespace }} get service {{ include "surfmonkey.fullname" . }}    # the node port is in PORT(S)
{{- else }}

     kubectl --namespace {{ .Release.Namespace }} port-forward service/{{ include "surfmonkey.fullname" . }} 9876:{{ .Values.service.port }}
     curl -s localhost:9876/health
{{- end }}
{{- if $k.apiKeys }}

3. Call it with an API key:
{{- if $k.managed }}

     export SURFMONKEY_API_KEY=$(kubectl --namespace {{ .Release.Namespace }} get secret {{ $k.secretName }} -o jsonpath='{.data.api-keys}' | base64 -d | head -n1)
{{- else }}

     the keys are in the "{{ $k.apiKeysEntry }}" entry of the Secret "{{ $k.secretName }}" (one per line)
{{- end }}
     curl -s -X POST localhost:9876/api/v1/screenshot -H "Authorization: Bearer $SURFMONKEY_API_KEY" \
       -H 'Content-Type: application/json' -d '{"url":"https://example.com"}' -o shot.png
{{- if and $k.managed .Values.keys.generate (not .Values.keys.apiKeys) }}

   The keys were generated and are kept in that Secret across upgrades. A renderer that cannot look the Secret up
   (`helm template`, Argo CD, Flux without a cluster connection) would generate new ones on every run:
   set keys.apiKeys, keys.adminKeys and keys.tokenSecret, or point keys.existingSecret at a Secret you manage.
{{- end }}
{{- else }}

3. WARNING: no API keys are configured, so the service accepts anonymous requests from anything that can reach it.
   Set keys.generate=true, keys.apiKeys or keys.existingSecret; restrict who can connect with networkPolicy.
{{- end }}
{{- if eq .Values.sandbox.mode "fallback" }}

The browser sandbox is on when the pod may create user namespaces and off otherwise (sandbox.mode=fallback);
`/api/v1/system/info` reports which. To keep it on under restricted policies, install packaging/docker/seccomp.json on
the nodes and set podSecurity.seccomp.type=Localhost with sandbox.mode=required.
{{- end }}
{{- if and .Values.autoscaling.enabled .Values.autoscaling.slots.enabled }}

The autoscaler reads the pod metric surfmonkey_browser_slots_in_use from the custom metrics API; without an adapter that
serves it (prometheus-adapter, KEDA) the HPA reports "unable to get metric" and does not scale. See
https://newfoundcodes.github.io/surfmonkey/deployment/helm/#autoscaling
{{- end }}
{{- if .Values.tests.enabled }}

Check the installation from inside the cluster:

     helm test {{ .Release.Name }} --namespace {{ .Release.Namespace }}
{{- end }}
{{- end -}}
