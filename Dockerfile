FROM golang:1.26 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -o /mongo-api .

FROM debian:stable-slim
WORKDIR /app/mongo-api
COPY --from=build /mongo-api ./mongo-api
# Holds the API keys; the volume mounted here takes over its owner
RUN mkdir data && chown nobody data
USER nobody
# Settings come from environment variables, or from a .env mounted in this directory
EXPOSE 9777
ENTRYPOINT ["./mongo-api"]
