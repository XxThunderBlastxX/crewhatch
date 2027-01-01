# The first two stages run on the building machine and make programs for the
# target, so an image for another processor needs no emulation.
FROM --platform=$BUILDPLATFORM oven/bun:1.4.5-alpine AS web
WORKDIR /src/web
COPY web/package.json web/bun.lock ./
RUN bun install --frozen-lockfile
COPY web ./
RUN bun run build

FROM --platform=$BUILDPLATFORM golang:1.27 AS go
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist ./web/dist
RUN make licences runners
ARG TARGETARCH
RUN GOARCH=$TARGETARCH make server

FROM alpine:3.22
LABEL org.opencontainers.image.source=https://github.com/XxThunderBlastxX/crewhatch
LABEL org.opencontainers.image.licenses=AGPL-3.0-only
COPY --from=go /src/bin/crewhatch /usr/local/bin/crewhatch
COPY --from=go /src/runners /srv/runners
COPY --from=go /src/web/dist/licences.txt /usr/share/licenses/crewhatch/licences.txt
ENV CREWHATCH_ADDR=0.0.0.0:8080 CREWHATCH_RUNNERS=/srv/runners
USER 10001:10001
EXPOSE 8080
CMD ["crewhatch"]
