{{- define "web-service.version" -}}
{{- $parts := splitList "@sha256:" .Values.image -}}
app.kubernetes.io/version: {{ first $parts | splitList ":" | last | quote }}
sternway/digest: {{ last $parts | trunc 7 | quote }}
{{- end }}

{{- define "web-service.container" -}}
image: {{ .Values.image }}
securityContext:
  allowPrivilegeEscalation: false
  readOnlyRootFilesystem: true
  capabilities:
    drop: [ALL]
env:
  {{- range $name, $value := .Values.env }}
  - name: {{ $name }}
    value: {{ $value | quote }}
  {{- end }}
  {{- range $name, $source := .Values.secretEnv }}
  - name: {{ $name }}
    valueFrom:
      secretKeyRef:
        name: {{ $source.secret }}
        key: {{ $source.key }}
  {{- end }}
  {{- with .Values.metricsPort }}
  - name: METRICS_PORT
    value: {{ . | quote }}
  {{- end }}
resources: {{- toYaml .Values.resources | nindent 2 }}
volumeMounts:
  - name: tmp
    mountPath: /tmp
{{- end }}
