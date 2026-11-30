# The cluster lab toolbox: what a trainee's terminals and a lab's scripts use against their cluster. The server pins it
# by digest (CRUCIBLE_TOOLBOX_IMAGE); bump these versions deliberately.
# Cross-compiled on the builder's platform (no emulated Go compile in a multi-arch build).
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS ready
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd cmd
COPY internal internal
# internal/awsops embeds the Terraform stacks through this package; the whole
# of cmd/crucible is built here, so it is needed even though the toolbox only
# runs `crucible ready`.
COPY deploy/stacks.go deploy/
COPY deploy/aws deploy/aws
COPY docs/user docs/user
ARG TARGETOS TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -o /crucible ./cmd/crucible

FROM alpine:3.22
ARG TARGETARCH
# renovate: datasource=github-releases depName=kubernetes/kubernetes
ARG KUBECTL=v1.34.1
# renovate: datasource=github-releases depName=helm/helm
ARG HELM=v3.19.0
# renovate: datasource=github-releases depName=derailed/k9s
ARG K9S=v0.50.15
# renovate: datasource=github-releases depName=argoproj/argo-cd
ARG ARGOCD=v3.6.1
# renovate: datasource=helm depName=vcluster registryUrl=https://charts.loft.sh
ARG VCLUSTER_CHART=0.37.7
RUN apk add --no-cache bash curl git jq ca-certificates \
 && curl -fsSL "https://dl.k8s.io/release/${KUBECTL}/bin/linux/${TARGETARCH}/kubectl" -o /usr/local/bin/kubectl \
 && curl -fsSL "https://get.helm.sh/helm-${HELM}-linux-${TARGETARCH}.tar.gz" | tar -xz -C /tmp \
 && mv "/tmp/linux-${TARGETARCH}/helm" /usr/local/bin/helm \
 && curl -fsSL "https://github.com/derailed/k9s/releases/download/${K9S}/k9s_Linux_${TARGETARCH}.tar.gz" | tar -xz -C /usr/local/bin k9s \
 && curl -fsSL "https://github.com/argoproj/argo-cd/releases/download/${ARGOCD}/argocd-linux-${TARGETARCH}" -o /usr/local/bin/argocd \
 && chmod +x /usr/local/bin/kubectl /usr/local/bin/helm /usr/local/bin/k9s /usr/local/bin/argocd \
 && rm -rf /tmp/linux-* \
 && mkdir -p /opt/crucible/vcluster \
 && helm pull vcluster --repo https://charts.loft.sh --version "${VCLUSTER_CHART}" -d /opt/crucible/vcluster
ENV VCLUSTER_CHART=/opt/crucible/vcluster/vcluster-${VCLUSTER_CHART}.tgz
COPY deploy/toolbox/vcluster-values.yaml /opt/crucible/vcluster/values.yaml
# Build guard: a lab's vCluster must stay namespaced. A bad values file or a chart bump that adds cluster-scoped
# objects (or objects outside the lab namespace) fails the build here.
RUN helm template vc "$VCLUSTER_CHART" -n lab-guard -f /opt/crucible/vcluster/values.yaml > /tmp/guard.yaml \
 && awk 'function end(){ if (kind != "" && !ns) { print "guard: " kind " has no metadata.namespace lab-guard"; bad=1 } kind=""; ns=0 } \
    /^---/ { end(); next } /^kind: / { kind=$2; if (kind ~ /^Cluster/) { print "guard: " kind; bad=1 } } \
    /^  namespace: lab-guard$/ { ns=1 } /^ *namespace: / && $2 != "lab-guard" { print "guard: " $0; bad=1 } \
    END { end(); exit bad }' /tmp/guard.yaml \
 && rm /tmp/guard.yaml
COPY --from=ready /crucible /usr/local/bin/crucible
# Authored lab content may still call the old crucible-ready command; it is `crucible ready` now.
RUN printf '#!/bin/sh\nexec crucible ready "$@"\n' > /usr/local/bin/crucible-ready && chmod +x /usr/local/bin/crucible-ready
# Login shells (the agent's terminals) get PS1 reset by /etc/profile, so set it again after it.
RUN printf '%s\n' "PS1='\\[\\e[33m\\]\$CRUCIBLE_CONTEXT\\[\\e[0m\\]:\$LAB_NAMESPACE \\w \\\$ '" > /etc/profile.d/crucible-prompt.sh
ENV HOME=/tmp PS1='\[\e[33m\]$CRUCIBLE_CONTEXT\[\e[0m\]:$LAB_NAMESPACE \w \$ '
CMD ["sleep", "infinity"]
