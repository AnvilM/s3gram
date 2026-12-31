FROM nginx:1.27-alpine
COPY default.conf.template /etc/nginx/templates/default.conf.template
COPY snippets /etc/nginx/snippets
# CORS is off unless the env file names origins.
ENV GATEWAY_CORS_ALLOWED_ORIGINS_REGEX="" \
    GATEWAY_S3_CORS_ALLOWED_ORIGINS_REGEX=""
EXPOSE 8080 8090
