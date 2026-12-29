# syntax=docker/dockerfile:1

# ─── dev stage ─────────────────────────────────────────────────────────────────
FROM node:26.15-alpine AS dev
WORKDIR /app
RUN chown -R node:node /app
USER node
COPY --chown=node:node package*.json ./
RUN npm ci
COPY --chown=node:node . .
EXPOSE 5173
CMD ["npm", "run", "dev", "--", "--host", "0.0.0.0"]

# ─── builder stage ─────────────────────────────────────────────────────────────
FROM node:26.15-alpine AS builder
WORKDIR /app
RUN chown -R node:node /app
USER node
COPY --chown=node:node package*.json ./
RUN npm ci
COPY --chown=node:node . .
RUN npm run build

# ─── prod stage (unprivileged, read-only rootfs compatible) ────────────────────
FROM nginx:1.31.11-alpine AS prod
LABEL org.opencontainers.image.title="verspaetungs-begleiter-frontend" \
      org.opencontainers.image.source="https://github.com/mgummich/train-delay-buddy" \
      org.opencontainers.image.licenses="MIT"
RUN sed -i 's|/run/nginx.pid|/tmp/nginx.pid|g; s|/var/run/nginx.pid|/tmp/nginx.pid|g' /etc/nginx/nginx.conf && \
    chown -R nginx:nginx /var/cache/nginx /var/log/nginx /etc/nginx/conf.d /usr/share/nginx/html
COPY --chown=nginx:nginx nginx.conf /etc/nginx/conf.d/default.conf
COPY --from=builder --chown=nginx:nginx /app/dist /usr/share/nginx/html
USER nginx
HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 \
    CMD wget -qO- http://127.0.0.1:8080/ >/dev/null || exit 1
EXPOSE 8080
ENTRYPOINT ["nginx", "-g", "daemon off;"]
