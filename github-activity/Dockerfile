FROM golang:1.27-alpine AS build
WORKDIR /src
# Dependencies first, so editing code doesn't download them again.
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# Static binary, there is no libc in the final image.
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /server ./cmd/server

# Nothing but the binary. It makes no TLS calls, so it doesn't need CA certificates.
FROM scratch
COPY --from=build /server /server
# Numeric because scratch has no /etc/passwd. 65532 is the usual "nonroot" id.
USER 65532:65532
HEALTHCHECK --interval=30s --timeout=4s --start-period=10s CMD ["/server", "-healthcheck"]
ENTRYPOINT ["/server"]
