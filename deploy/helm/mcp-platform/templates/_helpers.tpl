{{/*
Full name of the release (used for resources).
*/}}
{{- define "mcp-platform.fullname" -}}
{{- if .Values.fullnameOverride -}}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- $name := default .Chart.Name .Values.nameOverride -}}
{{- printf "%s-%s" .Release.Name $name | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}

{{/* Gateway service account name. */}}
{{- define "mcp-platform.gatewayServiceAccount" -}}
{{ include "mcp-platform.fullname" . }}-gateway
{{- end -}}

{{/* Secret containing runtime authentication values. */}}
{{- define "mcp-platform.authSecret" -}}
{{- .Values.auth.existingSecret | default (printf "%s-auth" (include "mcp-platform.fullname" .)) -}}
{{- end -}}

{{/* BuildKit endpoint used by the Manager's image builder. */}}
{{- define "mcp-platform.buildkitAddress" -}}
{{- if .Values.buildkitd.enabled -}}
{{- printf "tcp://%s-buildkitd:%d" (include "mcp-platform.fullname" .) (int .Values.buildkitd.port) -}}
{{- else -}}
{{- required "buildkitd.address is required when buildkitd.enabled=false" .Values.buildkitd.address -}}
{{- end -}}
{{- end -}}

{{/* Manager service account name (manager now owns K8s API access for MCP pods). */}}
{{- define "mcp-platform.managerServiceAccount" -}}
{{ include "mcp-platform.fullname" . }}-manager
{{- end -}}

{{/*
Common labels.
*/}}
{{- define "mcp-platform.labels" -}}
helm.sh/chart: {{ .Chart.Name }}-{{ .Chart.Version | replace "+" "_" }}
{{ include "mcp-platform.selectorLabels" . }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end -}}

{{/*
Selector labels (do not change across upgrades).
*/}}
{{- define "mcp-platform.selectorLabels" -}}
app.kubernetes.io/name: {{ include "mcp-platform.fullname" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{/*
Kubernetes namespace targeted by the runtime driver for MCP instances.
*/}}
{{- define "mcp-platform.runtimeNamespace" -}}
{{- .Values.runtime.namespace | default .Release.Namespace -}}
{{- end -}}
