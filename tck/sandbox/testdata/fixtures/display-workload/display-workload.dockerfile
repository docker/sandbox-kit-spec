FROM alpine:3.22
RUN apk add --no-cache bash ca-certificates curl git && adduser -D -u 1000 agent
COPY --chmod=0755 entrypoint /usr/local/bin/kit-tck-display-entrypoint
USER agent
WORKDIR /home/agent
ENTRYPOINT ["kit-tck-display-entrypoint"]
