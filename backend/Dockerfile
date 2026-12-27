FROM node:22-alpine AS web
WORKDIR /web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM golang:1.27-alpine AS build
WORKDIR /src
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
RUN CGO_ENABLED=0 go build -trimpath -o /out/ ./cmd/api ./cmd/tools

FROM gcr.io/distroless/static-debian12:nonroot AS tools
COPY --from=build /out/tools /tools
ENTRYPOINT ["/tools"]

FROM gcr.io/distroless/static-debian12:nonroot AS api
COPY --from=build /out/api /api
COPY --from=web /web/dist /web
ENV STATIC_DIR=/web
ENTRYPOINT ["/api"]
