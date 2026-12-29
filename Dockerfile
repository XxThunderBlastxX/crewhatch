FROM node:22-alpine AS web
WORKDIR /src/web
RUN npm install -g pnpm@10.28.0
COPY web/package.json web/pnpm-lock.yaml ./
RUN pnpm install --frozen-lockfile
COPY web ./
RUN pnpm build

FROM golang:1.27 AS go
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist ./web/dist
RUN make server runners

FROM alpine:3.22
RUN adduser -D -H crewhatch
COPY --from=go /src/bin/crewhatch /usr/local/bin/crewhatch
COPY --from=go /src/runners /srv/runners
ENV CREWHATCH_ADDR=0.0.0.0:8080 CREWHATCH_RUNNERS=/srv/runners
USER crewhatch
EXPOSE 8080
CMD ["crewhatch"]
