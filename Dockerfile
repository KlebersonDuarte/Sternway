FROM golang:1.27.5-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS source
ENV CGO_ENABLED=0
WORKDIR /source
COPY go.* ./
RUN go mod download
COPY api api
COPY cmd cmd
COPY internal internal

FROM source AS tests
ENTRYPOINT ["sh", "-c", "test -z \"$(gofmt -l .)\" && go vet ./... && go test ./..."]

FROM source AS build
RUN go build -trimpath -ldflags="-s -w" -o /sternway ./cmd/sternway

FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
LABEL org.opencontainers.image.source=https://github.com/KlebersonDuarte/sternway \
      org.opencontainers.image.licenses=Apache-2.0
COPY --from=build /sternway /sternway
ENTRYPOINT ["/sternway"]
