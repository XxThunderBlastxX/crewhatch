# Keep the same PostgreSQL major version, libc and data directory as compose.yaml.
FROM postgres:16-alpine AS build
RUN apk add --no-cache build-base
ADD --checksum=sha256:69f4019389af05dc1c9548deb8628e62878e6e207c03907f2b8af2016472cdaa https://codeload.github.com/pgvector/pgvector/tar.gz/refs/tags/v0.8.2 /tmp/vector.tar.gz
RUN mkdir /src && tar xzf /tmp/vector.tar.gz -C /src --strip-components=1 && \
    make -C /src OPTFLAGS="" with_llvm=no install DESTDIR=/out && \
    install -Dm644 /src/LICENSE /out/usr/share/licenses/pgvector/LICENSE

FROM postgres:16-alpine
COPY --from=build /out/ /
