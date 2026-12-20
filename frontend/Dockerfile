# Static admin UI served by nginx. The same nginx also proxies /api/admin/v1/ to the backend gateway,
# so the browser talks to one origin and no CORS configuration is needed.
FROM nginx:1.27-alpine

# The nginx image renders /etc/nginx/templates/*.template with envsubst at container start.
COPY nginx/default.conf.template /etc/nginx/templates/default.conf.template
COPY public/ /usr/share/nginx/html/

EXPOSE 8080
