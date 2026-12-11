# Image of the code execution sandbox: the one-shot runner plus Python.
# Context must be the project root.
#
#   docker build -f sandbox/Dockerfile -t justrag-sandbox:dev .
#   docker run --rm --network=none --read-only --cap-drop=ALL --tmpfs /tmp \
#     --tmpfs /work:mode=1777 -v "$PWD/sandbox/smoke.py:/smoke.py:ro" \
#     justrag-sandbox:dev python3 /smoke.py
#
# (On an SELinux host append ,z to the volume's "ro".)

FROM golang:1.26.12-alpine AS builder
WORKDIR /build

# Same default mirror as the main Dockerfile, for the same reason. Override:
#   docker build --build-arg GOPROXY=https://proxy.golang.org,direct …
ARG GOPROXY=https://goproxy.cn,direct
ENV GOPROXY=${GOPROXY}

COPY go-backend/go.mod go-backend/go.sum ./
RUN go mod download

COPY go-backend/ .
RUN CGO_ENABLED=0 GOOS=linux go build \
    -trimpath -ldflags "-s -w" \
    -o /sandbox-runner ./cmd/sandbox-runner/

FROM python:3.13-slim@sha256:168d3a5d10f2152f8e8d77b6843ac82c22a846cfefeef7afdf9aa630404e82a7
COPY sandbox/requirements.txt /tmp/requirements.txt
RUN pip install --no-cache-dir --root-user-action=ignore --disable-pip-version-check \
    --only-binary=:all: --require-hashes -r /tmp/requirements.txt \
    && rm /tmp/requirements.txt
COPY --from=builder /sandbox-runner /sandbox-runner

USER 65532:65532
WORKDIR /work
EXPOSE 8080
# The runner must be PID 1 (no init wrapper): only then can it kill everything
# a run left behind.
CMD ["/sandbox-runner"]
