# Compile the Next.js bundle once on the builder, without running Node under QEMU.
FROM --platform=$BUILDPLATFORM node:22-alpine AS build
WORKDIR /app
COPY package.json package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY . .
RUN npm run build

# Install native runtime modules for the target Alpine image on the same builder.
FROM --platform=$BUILDPLATFORM node:22-alpine AS production-deps
WORKDIR /app
COPY package.json package-lock.json ./
ARG TARGETARCH
RUN set -eu; \
    case "$TARGETARCH" in \
      amd64) cpu=x64 ;; \
      arm64) cpu=arm64 ;; \
      *) echo "Unsupported architecture: $TARGETARCH" >&2; exit 1 ;; \
    esac; \
    npm ci --omit=dev --os=linux --cpu="$cpu" --libc=musl --ignore-scripts --no-audit --no-fund; \
    test -f node_modules/@next/swc-linux-"$cpu"-musl/*.node; \
    test -f node_modules/@img/sharp-linuxmusl-"$cpu"/lib/*.node

FROM node:22-alpine
WORKDIR /app
ENV NODE_ENV=production
COPY --from=build /app/package.json /app/package-lock.json ./
COPY --from=production-deps /app/node_modules ./node_modules
COPY --from=build /app/.next ./.next
# Next.js serves files in `public/` directly at runtime. Keep the runtime
# image self-contained so branding, favicon, and other public assets work.
COPY --from=build /app/public ./public
EXPOSE 3000
CMD ["npm", "start"]
