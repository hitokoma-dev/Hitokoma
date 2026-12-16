# The hub as an image. It builds with Go alone: the page kit's built files are committed.
#
#   docker run -d --name hitokoma --restart unless-stopped -p 127.0.0.1:8080:8080 -v hitokoma:/data ghcr.io/hitokoma-dev/hitokoma
# Wait until docker ps shows (healthy) before requesting a sign-in link.
#   docker exec hitokoma /hitokoma login
#   claude mcp add -s user hitokoma -- docker exec -i hitokoma /hitokoma mcp

# Docker Hub's Go image, through Google's mirror: the same digest, and GitHub's runners
# reach it without the Docker Hub sign-in that Docker Hub refused on 16 December 2026.
FROM --platform=$BUILDPLATFORM mirror.gcr.io/library/golang:1.27.5 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY skill.go ./
COPY SKILLS SKILLS
COPY cmd cmd
COPY internal internal
ARG TARGETOS TARGETARCH
ARG VERSION=dev
ARG COMMIT=unknown
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
    -ldflags "-s -w -X github.com/hitokoma-dev/hitokoma/internal/version.Version=$VERSION -X github.com/hitokoma-dev/hitokoma/internal/version.Commit=$COMMIT" \
    -o /out/hitokoma ./cmd/hitokoma && mkdir /out/data

# No shell and no package manager: the image is the one program.
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/hitokoma /hitokoma
COPY LICENSE /LICENSE
# The data folder belongs to the user the hub runs as, so a volume mounted here does too.
COPY --from=build --chown=nonroot:nonroot /out/data /data
# Set here, and not only as arguments, so `docker exec … /hitokoma mcp` and `login` find
# the same data and the same port as the hub. HITOKOMA_MCP_COMMAND is what the hub's home
# screen tells its owner to connect an assistant with: from in here the hub can't know it.
# A container of another name sets its own.
ENV HITOKOMA_DATA_DIR=/data \
    HITOKOMA_ADDR=0.0.0.0:8080 \
    HITOKOMA_MCP_COMMAND="docker exec -i hitokoma /hitokoma mcp"
VOLUME /data
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=5s CMD ["/hitokoma", "health"]
ENTRYPOINT ["/hitokoma"]
