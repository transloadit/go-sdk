# Changelog

## v1.7.0

- `ListAssemblies`, `ListTemplates`, and `ListTemplateCredential` now send `sha384:`-prefixed HMAC-SHA384 signatures over the request's `params` JSON. In v1.6.0 they sent an unprefixed SHA-1 signature. Since mid-November 2026, the Transloadit API has accepted these prefixed SHA-384 signatures for keys configured with a SHA-1 or SHA-256 minimum.
- List requests include a fresh nonce in the signed params, so repeating a request with the same filters produces a different signature.

[Full changelog from v1.6.0](https://github.com/transloadit/go-sdk/compare/v1.6.0...v1.7.0)
