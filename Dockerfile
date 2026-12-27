# Site and packages are copied in by the deploy step; this image is the binary only.
FROM golang:1.27.5-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS build
WORKDIR /src
COPY . .
ENV CGO_ENABLED=0
RUN go build -o /sharehost ./cmd/sharehost

FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
COPY --from=build /sharehost /sharehost
USER nonroot
ENTRYPOINT ["/sharehost"]
