FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /server ./cmd/server

FROM scratch
COPY --from=build /server /server
USER 65532:65532
HEALTHCHECK --interval=30s --timeout=4s --start-period=10s CMD ["/server", "-healthcheck"]
ENTRYPOINT ["/server"]
