# Changelog

## v1.7.1

- IDs are now escaped in request addresses. An empty ID, `.` and `..` return an error before a request. Pass IDs unescaped.
- `GetAssembly`, `CancelAssembly`, `StartAssemblyReplay` and `WaitForAssembly` only accept the URL of an Assembly at the Transloadit API or at the configured `Endpoint`. Other URLs return an error before a request. Requests to Assembly URLs always use HTTPS at Transloadit, and do not follow redirects to another host.

[Full changelog from v1.7.0](https://github.com/transloadit/go-sdk/compare/v1.7.0...v1.7.1)

## v1.7.0

- `ListAssemblies`, `ListTemplates`, and `ListTemplateCredential` now send `sha384:`-prefixed HMAC-SHA384 signatures over the request's `params` JSON. In v1.6.0 they sent an unprefixed SHA-1 signature. Since mid-November 2026, the Transloadit API has accepted these prefixed SHA-384 signatures for keys configured with a SHA-1 or SHA-256 minimum.
- List requests include a fresh nonce in the signed params, so repeating a request with the same filters produces a different signature.
- Assembly file results expose the API's `cost` field as `FileInfo.Cost`.
- Each example has its own Go package, including the new example for signing Smart CDN URLs.

[Full changelog from v1.6.0](https://github.com/transloadit/go-sdk/compare/v1.6.0...v1.7.0)
