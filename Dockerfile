FROM alpine:3.21
RUN apk add --no-cache kubectl ca-certificates \
 && adduser -D -u 10001 app
COPY bin/server /usr/local/bin/server
USER 10001
ENTRYPOINT ["/usr/local/bin/server"]
