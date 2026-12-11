{{- define "mailsail.name" -}}{{ .Chart.Name }}{{- end -}}

{{- define "mailsail.fullname" -}}
{{- if contains .Chart.Name .Release.Name -}}{{ .Release.Name | trunc 63 | trimSuffix "-" }}
{{- else -}}{{ printf "%s-%s" .Release.Name .Chart.Name | trunc 63 | trimSuffix "-" }}{{- end -}}
{{- end -}}

{{- define "mailsail.labels" -}}
app.kubernetes.io/name: {{ include "mailsail.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version }}
{{- end -}}

{{- define "mailsail.selector" -}}
app.kubernetes.io/name: {{ include "mailsail.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{- define "mailsail.image" -}}
{{ .Values.image.repository }}:{{ .Values.image.tag | default .Chart.AppVersion }}
{{- end -}}

{{- define "mailsail.masterKeySecret" -}}
{{- .Values.masterKey.existingSecret | default (printf "%s-master-key" (include "mailsail.fullname" .)) -}}
{{- end -}}

{{- define "mailsail.databaseSecret" -}}
{{- .Values.database.existingSecret | default (printf "%s-database" (include "mailsail.fullname" .)) -}}
{{- end -}}

{{/* The environment shared by the server and the backup job. */}}
{{- define "mailsail.env" -}}
- name: MAILSAIL_DATABASE_URL
  valueFrom:
    secretKeyRef:
      name: {{ include "mailsail.databaseSecret" . }}
      key: url
- name: MAILSAIL_MASTER_KEY_FILE
  value: /secrets/master.key
- name: MAILSAIL_PUBLIC_URL
  value: {{ .Values.publicURL | quote }}
{{- with .Values.mailHost }}
- name: MAILSAIL_MAIL_HOST
  value: {{ . | quote }}
{{- end }}
- name: MAILSAIL_TRUSTED_PROXIES
  value: {{ .Values.trustedProxies | quote }}
- name: MAILSAIL_SMTP_ADDR
  value: ":2525"
- name: MAILSAIL_STORAGE_KIND
  value: {{ .Values.storage.kind | quote }}
{{- if eq .Values.storage.kind "local" }}
- name: MAILSAIL_STORAGE_LOCAL_PATH
  value: /data/blobs
{{- else }}
- name: MAILSAIL_STORAGE_S3_ENDPOINT
  value: {{ .Values.storage.s3.endpoint | quote }}
- name: MAILSAIL_STORAGE_S3_REGION
  value: {{ .Values.storage.s3.region | quote }}
- name: MAILSAIL_STORAGE_S3_BUCKET
  value: {{ required "storage.s3.bucket is required" .Values.storage.s3.bucket | quote }}
- name: MAILSAIL_STORAGE_S3_PATH_STYLE
  value: {{ .Values.storage.s3.pathStyle | quote }}
- name: MAILSAIL_STORAGE_S3_ACCESS_KEY_ID
  valueFrom:
    secretKeyRef:
      name: {{ required "storage.s3.existingSecret is required" .Values.storage.s3.existingSecret }}
      key: access-key-id
- name: MAILSAIL_STORAGE_S3_SECRET_ACCESS_KEY
  valueFrom:
    secretKeyRef:
      name: {{ .Values.storage.s3.existingSecret }}
      key: secret-access-key
{{- end }}
{{- range $k, $v := .Values.extraEnv }}
- name: {{ $k }}
  value: {{ $v | quote }}
{{- end }}
{{- end -}}
