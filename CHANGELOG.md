# Changelog

## v1.11.0

- `StartAssembly` and `StartAssemblyReplay` now use a fresh connection for each start. Before, a start could fail when a proxy or load balancer had closed a connection the SDK reused. This adds a little time to each start.
- After a dropped connection, `StartAssembly` no longer leaves it unclear whether an Assembly was created. It returns an error asking you to check the Assembly status before starting another, and does not retry by itself. When the Assembly ID is known, it is returned in `AssemblyInfo`.
- If the API refuses a start, the Assembly ID it returns is now available in `AssemblyInfo`, next to the unchanged error. Code that only checks whether `AssemblyInfo` is nil, and not the error, will now see a value on a refusal.
- A start answer without an Assembly ID is treated as uncertain rather than as a finished Assembly.
- Notifications and error answers whose `message` is a structured object, including nested parent Assembly statuses, are now read correctly instead of being dropped.

## v1.10.0

- Updating a Template with Go SDK v1.2.0 to v1.9.0 could unintentionally turn off Require Signature for that Template if you did not include that field; please check your Templates' signature setting. `UpdateTemplate` now only sends the name, content and `RequireSignatureAuth` if you set them, and everything else stays as it is. A Template with empty content therefore leaves the current content as it is, so `UpdateTemplate` cannot remove all steps. Setting `RequireSignatureAuth` to `false` therefore no longer turns the setting off. To do that on purpose, call the new `SetTemplateRequireSignatureAuth` with `false`.
- Signed Smart CDN URLs now work for file names with parentheses and similar characters.
- Signed Smart CDN URLs contain one `sig` parameter.
- Fixed a data race in nonce generation when one Client is shared between goroutines.
- Network errors no longer include the request URL. It could contain your Auth Key, a signature or an Assembly URL.
- A trailing slash in `Endpoint` no longer leads to double slashes in request URLs.
- An error answer whose `message` is not a text, for example an object, keeps its error code. The message is then the JSON of that value.
- `StartAssembly` returns an error instead of crashing if a reader passed to `AddReader` is nil.
- `WaitForAssembly` returns an error if the API answers without an Assembly status, for example with `null` or `{}`. Before, this counted as a finished Assembly.
- `WaitForAssembly` no longer ends with an error when the rate limit is reached. It waits as long as the API asks for and goes on, until the context ends. If the context's deadline would pass before the wait ends, the error is returned at once.
- API calls no longer follow redirects.
- `StartAssembly` now returns the Assembly status if the Template contains a `redirect_url`. The redirect is not followed.

## v1.9.0

- When the rate limit is reached, `StartAssembly` and `StartAssemblyReplay` now wait as long as the API asks for and try again, up to 3 times. These calls can therefore take longer than before, often up to a minute more per attempt. Canceling the context ends the wait. If the context's deadline would pass before the wait ends, the error is returned at once.
- Files are only uploaded again if all of them can be rewound, as files on disk can. Otherwise, the error is returned at once, as before.
- The new `RateLimitRetries` in `Config` sets the number of retries. Set it to 0 to turn them off. It is 3 in `DefaultConfig`. If you create your own `Config` without `DefaultConfig`, there are no retries unless you set it.

`Config` has a new field. If your code creates it without field names, add the names.

## v1.8.0

- If reading a file failed halfway, the SDK could upload an incomplete file without an error. `StartAssembly` now returns the read error, so it can return an error where it returned none before. It also closes all files and no longer prints upload errors to the console.
- `ParseNotification` checks the signature of a notification from Transloadit and returns its content as a `NotificationStatus`.
- `CreateBearerToken` requests a short-lived access token, with an optional scope and audience.
- `AssemblyInfo` has new fields for warnings, for example about a trimmed or watermarked file, and for the region, stream addresses and details of a failed command.
- The new optional `ClientName` in `Config` lets a tool that is built on the SDK send its own name and version to Transloadit.

`AssemblyInfo` and `Config` have new fields. If your code creates them without field names, add the names.

[Full changelog from v1.7.1](https://github.com/transloadit/go-sdk/compare/v1.7.1...v1.8.0)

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
