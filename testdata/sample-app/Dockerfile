FROM golang:1.27.5 AS build
WORKDIR /src
COPY main.go .
RUN CGO_ENABLED=0 go build -o /sample-app main.go

FROM scratch
COPY --from=build /sample-app /sample-app
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/sample-app"]
