{{- define "gluelb.image" -}}
{{ .Values.image.repository }}:{{ .Values.image.tag | default (printf "v%s" .Chart.AppVersion) }}
{{- end }}
{{- define "gluelb.secret" -}}
{{ .Values.existingSecret | default "gluelb-key" }}
{{- end }}
{{- define "gluelb.env" -}}
- {name: ZONE, value: {{ .Values.zone | quote }}}
- {name: NAMESPACES, value: {{ required "namespaces is empty, so nothing could be published; use [\"*\"] to allow all" (join "," .Values.namespaces) | quote }}}
- {name: DEFAULT, value: {{ .Values.default | quote }}}
{{- range $k, $v := .Values.env }}
- {name: {{ $k }}, value: {{ $v | quote }}}
{{- end }}
{{- end }}
