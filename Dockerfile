ARG NGINX_BASE=nginx@sha256:a8b39bd9cf0f83869a2162827a0caf6137ddf759d50a171451b335cecc87d236
FROM scratch AS runtime
COPY devops /devops
USER 501:501
ENTRYPOINT ["/devops"]
FROM ${NGINX_BASE} AS gateway
COPY web.conf /etc/nginx/conf.d/default.conf
COPY dist/ /usr/share/nginx/html/
