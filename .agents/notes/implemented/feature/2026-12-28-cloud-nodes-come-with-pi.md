# Agent Note: Cloud nodes come with Pi

Status: implemented

## Problem

`everyapi-pi` was unavailable on every cloud node with "pi CLI not found on PATH", because the images did not install Pi, and the pool refused work for it. Small tasks that should go to a cheap model could only run on computers where somebody had installed Pi by hand. This takes back one point of [Pi runs through EveryAPI](2026-12-27-pi-runs-through-everyapi.md), which left Pi out of cloud nodes.

## Decision

- **Pi is a tool of the `base` layer** in `provision.sh`, so [images and nodes without one](2026-12-26-cloud-nodes-start-from-layered-images.md) both have it.
- **It is the standalone build from Pi's GitHub release**, checked against the `SHA256SUMS` of that release. It lies in `/usr/local/lib/pi` with a link in `/usr/local/bin`, because the program reads its themes from its own folder.
- **`everyapi-pi` is among the default `cloud_pool.providers`**, so the pool takes work for it and a node says when Pi is missing.
- **The sign-in starts Pi only where it is installed.** The same script restores the token of nodes that exist already, and those from older images have no Pi.
- **`seal` refuses an image with a `.pi` folder**, where Pi keeps its sign-ins.

## Alternatives considered

- **The npm package `@earendil-works/pi-coding-agent`**: the install command that Kaji shows for Pi. It needs Node.js 22, which only the `node` layer has and the base leaves out on purpose.
- **Install Pi from the daemon when a session asks for it**: nodes that exist already would get it too. The program folder belongs to root, and the first session would wait for a download of 60 MB.

## Consequences

- The base image grows by about 126 MB.
- Nodes that exist already get no Pi. They are replaced as the pool ends them, or Pi is installed there by hand.
- A `cloud_pool.providers` that is set in `config.yaml` stays as it is and needs `everyapi-pi` added.
- Pi offers the models of the node's EveryAPI token. Installing it does not bring a model such as DeepSeek to an account whose routing groups lack it.

## Verification

- `TestSignInStartsPiWhereItIsInstalled` runs the sign-in script with and without Pi.
- By hand on 2026-12-28 on a cloud node with Ubuntu 24.04 for amd64: the steps of `provision.sh` installed Pi 1.12.0, and `kaji provider verify` got answers from `everyapi-pi/gpt-6-luna` and `everyapi-pi/smart-everyapi`. `deepseek-v4.1-flash` was refused, because the node's key has no access to it.
- Not run: an image build and a node at a real cloud, and Pi on arm64.
