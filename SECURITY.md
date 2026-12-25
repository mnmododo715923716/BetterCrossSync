# BetterCrossSync security policy

BetterCrossSync is an independent fork of [CrossSync](https://github.com/Sanket-Baviskar/CrossSync). See the [security model](README.md#security-model) and [relay protocol](docs/PROTOCOL.md#self-hosted-relay) for how credentials and content are handled.

## Reporting a vulnerability

Keep technical details private. If **Security → Report a vulnerability** is available on this fork, use it for issues in the relay, the modified clients, or their deployment scripts. If no private channel is available, ask the maintainer for a private contact before sharing sensitive details. For problems reproduced in the original project, follow [the upstream reporting policy](https://github.com/Sanket-Baviskar/CrossSync/blob/main/SECURITY.md).

Include the affected commit, operating systems, connection mode, expected behavior, and a minimal reproduction using dummy data. Remove login keys, device tokens, private keys, addresses, clipboard content and personal files from logs and screenshots.

## Protect your installation

A relay can read the content it forwards. Use a trusted server and one instance per group of trusted devices. If a device or login key is compromised, rotate the shared key, recreate the service, and sign in again on all devices. If the TLS private key may have leaked, replace the server identity as well and verify the new fingerprint through a trusted channel.

[English instructions](README.md#security-model) · [中文说明](README.zh-CN.md#安全与隐私)
