{{- define "sysrunc-k3s.name" -}}
{{- default (printf "%s-k3s" .Release.Name) .Values.fullnameOverride | trunc 50 | trimSuffix "-" -}}
{{- end -}}
{{- define "sysrunc-k3s.selector" -}}
app.kubernetes.io/name: sysrunc-k3s
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}
{{- define "sysrunc-k3s.labels" -}}
{{ include "sysrunc-k3s.selector" . }}
w7.cc/group-name: {{ .Release.Name | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | quote }}
{{- end -}}
{{- define "sysrunc-k3s.claim" -}}
{{- default (include "sysrunc-k3s.name" .) .Values.persistence.existingClaim -}}
{{- end -}}
{{- define "sysrunc-k3s.token" -}}
{{- default (printf "%s-token" (include "sysrunc-k3s.name" .)) .Values.token.existingSecret -}}
{{- end -}}
