# Build context = this directory (backend): docker build .
FROM golang:1.25-alpine AS build
ENV GOTOOLCHAIN=local \
    CGO_ENABLED=0 \
    GOOS=linux
WORKDIR /src
# Dependencies first (cached layer). go.sum is committed, so no go mod tidy is needed.
COPY go.mod go.sum ./
RUN go mod download && go mod verify
COPY . .
RUN go build -trimpath -ldflags="-s -w" -o /out/s3gram ./cmd/s3gram
# The data directory is created here so that the named volume is writable by nonroot.
RUN mkdir /data

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/s3gram /app/s3gram
COPY --from=build --chown=65532:65532 /data /data
USER nonroot:nonroot
EXPOSE 8080 8081
ENTRYPOINT ["/app/s3gram"]
