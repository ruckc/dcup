# Docker Compose Image Updater (dcup)

A CLI utility to scan your `docker-compose.yml`, list all images, check for updated tags, and interactively update your compose file.

## Features
- Lists all images in your `docker-compose.yml`
- Checks Docker Hub for newer tags matching your tag format
- Prompts you to select which tags to update
- Updates your `docker-compose.yml` in-place

## Usage

1. Place this tool in the same directory as your `docker-compose.yml`.
2. Run:

```sh
go run main.go
```

or build and run:

```sh
go build -o dcup
./dcup
```

## Requirements
- Go 1.21+
- Internet access to query Docker Hub

## TODO
- Support for private registries
- More advanced tag filtering
