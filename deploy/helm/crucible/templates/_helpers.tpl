{{- define "crucible.image" -}}{{ if and .Values.image.digest (not (regexMatch "^sha256:[a-f0-9]{64}$" .Values.image.digest)) }}{{ fail "image.digest must be sha256:<64 hex>" }}{{ end }}{{ .Values.image.repository }}{{ if .Values.image.digest }}@{{ .Values.image.digest }}{{ else }}:{{ .Values.image.tag }}{{ end }}{{- end -}}
{{- /* a size map as CRUCIBLE_HOSTED_CLUSTER_* reads it: "cpu=4,memory=8Gi", keys sorted */ -}}
{{- define "crucible.sizes" -}}{{ $l := list }}{{ range $k, $v := . }}{{ $l = append $l (printf "%s=%v" $k $v) }}{{ end }}{{ join "," $l }}{{- end -}}
