# Serverinventar: ein Go-Programm, Frontend eingebettet. Läuft als Nicht-root ohne Shell.
FROM golang:1.27 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
RUN mkdir -p /keys /model /run/model && CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /serverinventory ./cmd/serverinventory
# die Helfer-Programme für alle Systeme, zum Herunterladen in der App
RUN scripts/build-helpers.sh /helpers "${VERSION}"

FROM gcr.io/distroless/static-debian13:nonroot
LABEL org.opencontainers.image.licenses="Apache-2.0" org.opencontainers.image.source="https://github.com/mtsonline/serverinventory"
COPY --from=build /serverinventory /serverinventory
COPY --from=build /helpers /helpers
COPY LICENSE /LICENSE
# hier legt der Sammler seinen Schlüssel ab (eigenes Volume)
COPY --from=build --chown=nonroot:nonroot --chmod=700 /keys /keys
# Sprachmodell und der Socket dazu (eigene Volumes, sie übernehmen den Besitzer von hier)
COPY --from=build --chown=nonroot:nonroot --chmod=755 /model /model
COPY --from=build --chown=nonroot:nonroot --chmod=700 /run/model /run/model
EXPOSE 8080
USER nonroot:nonroot
HEALTHCHECK NONE
ENTRYPOINT ["/serverinventory"]
CMD ["serve"]
