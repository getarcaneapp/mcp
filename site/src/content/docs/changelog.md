---
title: Changelog
description: What each arcane-mcp release brings, for the people who run it, starting with v3.0.0, the first release, and how later releases are recorded.
---

This page is for the people who install and run arcane-mcp. It describes each release by what it lets you do and what you may have to change, not commit by commit. The commit-level notes are on each [GitHub release](https://github.com/getarcaneapp/mcp/releases).

## Unreleased

### Behaviour changes

- **`gitops.update` can now ask for confirmation.** It asks when `discoverPrune` is `true`, and so does `gitops.create`: from then on every run of that sync, scheduled ones included, may delete projects and their files. It also asks when `autoSync` is turned on for a sync that has `discoverPrune` on, because that starts such a run at once. Any other `gitops.update` still does not ask. See [Safety](/mcp/safety/#when-it-depends-on-the-arguments).
- **`git_repository.update` now asks for confirmation when it sends `url`.** The GitOps syncs of the repository read the new address from their next run on, and a discovery sync with `discoverPrune` on then deletes the projects whose compose file is not there.

### New address

- **The project is now at [getarcaneapp/mcp](https://github.com/getarcaneapp/mcp)**, in the Arcane organization on GitHub. It was at `jmrplens/arcane-mcp`, and links to that address still work. The names of the npm, PyPI, NuGet and Homebrew packages do not change.
- **The documentation is now at [getarcaneapp.github.io/mcp](https://getarcaneapp.github.io/mcp/)**. It was under `docs.jmrp.io`.
- **Verifying a version up to v3.2.0** takes another form of `gh attestation verify`, because its signature names the former address. See [Verifying a release](/mcp/operations/security/#verifying-a-release).

### Licence

- **arcane-mcp is now under the BSD 3-Clause License** (`BSD-3-Clause`), the same licence as Arcane, from the next release on. Versions up to v3.2.0 stay under the MIT License. If you redistribute the server, keep the new `LICENSE` with it.

### Arcane version

- Made for **Arcane v3.6.0** (v3.5.1 before). An older Arcane 3.x still works: the new actions are refused there with the release that added them, and the help names the main differences of an older release.
- **559 actions in 55 domains**: 8 new ones, and none removed or renamed.

### New actions

- **An authenticator app as a second factor**: `passkey.totp_registration_begin` returns the secret to add to the app and its QR code as a picture, `passkey.totp_registration_finish` saves the app with a code it shows and turns MFA on, `passkey.totp_use` completes a login with a code, `passkey.step_up_totp` authenticates you again with one, and `passkey.totp_delete` removes the app and asks for confirmation. Like the other actions on your own account they need a session login (`ARCANE_USERNAME` and `ARCANE_PASSWORD`), except `passkey.totp_use`, which is public. Do not turn MFA on for the account this server logs in with: its next login would fail.
- **`image.untag`** removes one tag of an image and never the image itself. It asks for confirmation. Arcane refuses the last tag with 409: use `image.delete` for that one.
- **`environment.install_script_get`** returns the script that installs an Arcane agent as a systemd service, with Docker Compose or with `docker run`. It only returns the text, so you can read what the install command runs.
- **`s3_destination.authorize`** signs in to Google Drive in two calls. Its last answer is a lasting credential to the files Arcane keeps there. The assistant is told to warn you before you sign in, and you can connect Google Drive in Arcane's own web page instead. The assistant passes the credential to `s3_destination.create` or `s3_destination.update` and should not repeat it. To leave the action out, set `ARCANE_MCP_EXCLUDE_TOOLS=s3_destination.authorize`. No live test covers a successful sign-in, which needs a Google account.

### What Arcane v3.6.0 changes

- **Backups can go to an SFTP server or to Google Drive**, not only to S3. The `s3_destination` actions keep their name and take `type` (`s3`, `sftp` or `google_drive`, and `s3` when left out). For SFTP, `s3_destination.test_configuration` returns the host key the server showed, and with `hostKey` Arcane refuses a server that shows another one. These backups need an Arcane that runs as a container of the Docker it manages, or directly on that host. Otherwise the connection test passes and every backup fails with `failed to find Arcane's network for Rustic`. `environment.sync` sends these destinations to the agents too, but not to one older than v3.6.0, and only the manager's log says so.
- **A GitOps sync can find your stacks by itself.** `gitops.create` with `mode` `discover` scans a branch for compose files and keeps a sync and a project for each directory that has one. `discoverPath`, `discoverInclude` and `discoverExclude` choose what it finds, and `gitops.list` with `parentSyncId` lists what it made.
- **`discoverPrune` deletes projects.** It is off by default. When it is on and a stack's compose file is gone from its directory, the next run deletes the project with its containers and files. Named volumes stay. Moving or renaming the directory counts as that. Renaming only the compose file, to another name Arcane looks for, does not.
- **A Git sync goes on when its call is cut.** Read `gitops.status` before you call `gitops.sync` again.
- **`${ARCANE_GIT_COMMIT}`** in the compose files of a project of a Git sync is the full hash of the commit it was deployed from. It is empty in a Swarm stack.
- **Projects**: a project with a finished job counts as running when other services wait for that job, such as a migration. An older Arcane calls it partially running. `project.compose` shows the pull policy of each Compose job.
- **Variable providers**: a provider can have a schedule of its own, `refreshInterval` of `variable.provider_create` and `variable.provider_update`. `job.list` shows it as `provider-refresh:<providerId>`, and the shared `provider-refresh` job then skips that provider. It runs even while the shared schedule is off. Bitwarden Secrets Manager is a new preset of `variable.provider_presets`.
- **Logins and users**: `auth.login` says how to finish a login with MFA, with `passkey`, `totp` or both in `mfa.methods`. `user.get`, `user.list` and `auth.me` show the roles each group gives. An OIDC login loads the user's picture from the provider, over one set by hand with `auth.avatar_upload`.
- **A notification when the vulnerability risk score gets too high**: set `vulnerabilityRiskAlertThreshold` with `settings.environment_update` (0, the default, is off). `notification.dispatch`, `notification.test` and the events of a mobile device take `risk_alert`. A device registered before the update gets it only after `mobile_push.device_update` turns it on.
- **What uses an image**: `vulnerability.overview` names its stacks, projects and containers, and `usedBy` in `image.list` the Swarm stacks. `swarm_stack.list` tells which stacks have an image update (`updateInfo`).
- **Agents**: `environment.deployment_snippets` and `swarm_node.agent_deployment_create` also return `installCommand`, one command that installs the agent. It holds the enrollment token, so keep it private, like `dockerRun`.
- **Registries**: `registry.create` without a `url` stores a login for Docker Hub, where an older Arcane answers 400. An empty `url` in `registry.update` moves the registry to Docker Hub.
- **Upgrades**: `system.upgrade_check`, `system.upgrade` and `system.upgrade_job_start` also work for an Arcane that runs as a plain binary, outside a container.
- **Settings**: `instanceName` is the name shown in browser titles, `oidcPictureClaim` the claim an OIDC login takes the picture from, and `rowActionsStyle` a new preference of `auth.profile_update`. `settings.categories` has a new category `providers`, and `s3destinations` is now `remotedestinations`.
- **Logs, stats and commands in a container of the manager's own environment**: an account that is not a global administrator and may use them in the whole environment now gets a plain 404 for a container that does not exist. Before, the stream opened and then failed.
- **Times of a user**: `createdAt`, `updatedAt` and `lastLogin` are now real UTC times. An older Arcane that runs in another time zone gives its local time marked as UTC.

### Fixes

- The guide on volume backups (`arcane://guides/back-up-and-restore-a-volume`) showed a schedule of six fields, which Arcane refuses. It shows one of five.

## v3.2.0 (2026-12-30)

### Behaviour changes

- **Excluding `container.exec` also removes the new `container.exec_command`**, because both run a command in a container. If you set `ARCANE_MCP_EXCLUDE_TOOLS=container.exec`, you have nothing to change. Excluding only `container.exec_command` leaves `container.exec`. See [Safety](/mcp/safety/#exclusions).
- **A registry with a login over plain HTTP** needs `insecure` true on Arcane v3.5.1. Set it with `registry.update` if you browse one. Without it Arcane does not send the saved login and answers 400. A registry on `localhost` or a loopback address is exempt.
- **`project.destroy` with `removeVolumes`** on Arcane v3.5.1 removes only the volumes the compose file declares now. A volume taken out of the file since the last deploy stays. Remove it with `volume.delete`. When the compose file does not load, or is gone, it removes every volume of the project that its containers mount, declared or not.

### Arcane version

- Made for **Arcane v3.5.1** (v3.5.0 before). An older Arcane 3.x still works: the new actions are refused there with the release that added them, and the help names the main differences of an older release.
- **551 actions in 55 domains**: 2 new ones, and none removed or renamed.

### New actions

- **`container.exec_command`** runs one program in a container without a shell. It works in an image that has no shell, takes standard input (up to 1 MiB), and returns the standard output, the standard error and the exit code apart. The agent needs Arcane v3.5.1 too. `container.exec` still runs a shell command line, on any Arcane 3.x. At the time limit the program is not stopped, and the answer says so. Like `container.exec`, it runs without asking first. See [Running a program without a shell](/mcp/streams-and-files/#running-a-program-without-a-shell).
- **`diagnostics.database_stream`** shows Arcane's own database: its size, its tables with their rows, and its connection pools.

### What Arcane v3.5.1 changes

- **Volume exports can be read back.** `upload.chunk_get` and `upload.session_download` now read the session `volume.export` makes, so a volume can be downloaded, or copied to another environment chunk by chunk. Arcane v3.4.0 to v3.5.0 answers 403. An export over `ARCANE_MCP_MAX_DOWNLOAD_BYTES` is refused before the download and its session stays.
- **Projects**: `project.destroy` also takes down a project whose compose file does not load, finding its containers by their Compose labels. It answers 409, with nothing removed, when they may belong to another project or when `removeVolumes` would delete a volume none of them uses. A service that ends with exit code 0 no longer fails `project.deploy` or `updateservices` of `project.lifecycle`.
- **GitOps**: a bidirectional sync pulls the `.env` of `backupDirectory` too, except the keys the project sets itself, and never commits the project's. `gitops.backup_preview` does not show that change. A backup sync removes from the repository a listed file the project no longer has, where an older Arcane fails.
- **Containers**: `container.redeploy` and `container.edit` keep the static addresses of a container. An edit that sends `networkingConfig` sets only the addresses it names. `container.generate_compose` keeps the options of the container (limits, capabilities, security options, static addresses and more), and its file uses the existing networks and volumes.
- **Registries and images**: `registry.test` passes for a plain HTTP registry with `insecure` true without the Docker daemon's `insecure-registries`. `registry.repositories` has no maximum `limit`, and 0 or -1 returns every name (100 at most before). `image_update.check_ref` answers a registry failure with its own status (404, 400, 503 or 504), not 500. `image.patch_targets` has `patchRemoved`, true when the patched image is no longer on the host. On Podman, `project.build` and `image.build` refuse a Dockerfile that needs BuildKit and say why.
- **Swarm**: `swarm.status` says `locked` for a manager that needs its unlock key after a restart, and `swarm.leave` with `force` takes such a manager out of the swarm. The question of `swarm.leave` now says so. `swarm.init` with `autoLockManagers` turns autolock on. `swarm_service.logs` names the task that wrote each line in its `service` field. `swarm_stack.render_config` renders a stack whose config or secret files are not saved yet and names them in `warnings`.
- **Podman**: `podman_pod.lifecycle` `stop` also stops a pod that is Degraded, and is refused with 409 while a container of the pod is paused. Before, both were reported as completed and nothing stopped. The build cache prune of `system.prune_all` is Podman's image prune, so it also removes the untagged images no container uses, even when `images` is left out. The question says so.
- **Backups**: `backup.upload_to_s3` and `volume_backup.upload_to_s3` answer 502 when the S3 destination cannot be reached, and 504 when it does not answer within 30 seconds. `project_backup.get` gives the name of the S3 destination and whether the copy is there. A path that is not in a backup, or is a file, answers 404 in `backup.browse_files` and `volume_backup.browse_files`.
- **Notifications**: `notification.settings_delete` answers 404 for a provider that was never saved, and `notification.test` answers 502, not 500, when the message cannot be delivered.
- **Short answers**: `server.app_version` and `environment.version` take `releaseNotes: false`, which leaves the text of the release notes out.
- **Users**: a null `displayName`, `email` or `locale` in `user.update` clears it.
- **Settings**: `settings.categories` and `settings.search` show connectivity and branding to a caller with `settings:update`, and list `autoUpdate`, `pollingInterval` and `scheduledPruneEnabled` under the job schedules.
- **Jobs and variables**: `job.run` with `restart` also restarts `filesystem-watcher`, and an unknown job answers 404 there and in `job.list_runs`. `variable.sync_status` names each environment in `environmentName`, and `vulnerability.ignored` also finds a record by its own ID.
- **Clearer refusals**: 409 for a container already connected to a network or not connected to it, and for a Podman secret name already in use. The 400 of `system.convert_docker_run` gives the reason. With an `APP_URL` that passkeys cannot use, the passkey actions answer 409 and name `ARCANE_APP_URL`. Many messages now say "agent" where they said "environment".

### Fixes

- `project.compose`, `project.runtime`, `project.update` and other actions that return services no longer put null in the structured result for some fields of a service: durations (a healthcheck's, `stop_grace_period`, deployment delays), the `mode` of a config or secret, a ulimit with one value, `extra_hosts`, a build's `ssh` keys and the device rates of `blkio_config`. Arcane sends them in another type than its document says, such as `"30s"` or `"0440"` for a number, and the server now accepts it. See [Output schemas](/mcp/reference/output-schemas/#relaxed-on-purpose).
- The `input` of `container.attach` no longer comes back in a safe-mode preview or in the error of a refused call. Only its size does. `stdin` of `container.exec_command` is treated the same way.
- What a program prints can no longer close the code block it is shown in, in `container.exec`, `container.attach` and the log actions. Text after a line of three backticks looked like the server's own.
- `upload.session_download` answers with an error, not an empty success, when the file is over `ARCANE_MCP_MAX_DOWNLOAD_BYTES` and the credential may not read the session's size first.

## v3.1.0 (2026-12-27)

### Behaviour changes

- **`ARCANE_URL` or `ARCANE_API_KEY` with only commas is refused.** The server no longer starts with such a value, which a template gives when its variables are empty. Before, it could start over HTTP with no Arcane to talk to, or send the comma as the API key.
- **`ARCANE_SKIP_TLS_VERIFY` now warns at startup**, and the server refuses to start with it and the new `ARCANE_CA_CERT` together. If you used it for a self-signed certificate, use `ARCANE_CA_CERT` instead ([below](#private-and-self-signed-certificates)).
- **An environment's job intervals** are no longer changed with `settings.environment_update` on Arcane v3.5.0, which refuses them. Use `job.schedules_update`.

### Arcane version

- Made for **Arcane v3.5.0** (v3.4.2 before). An older Arcane 3.x still works: the new actions are refused there with the release that added them, and the help names the main differences of an older release.
- **549 actions in 55 domains**: 13 new ones, and none removed or renamed.

### New actions

- **Plugins** (`plugin`, a preview in Arcane): list the plugins of an environment (`plugin.list`), read a plugin's page (`plugin.page_get`), run one of its commands (`plugin.call`), browse and change the registries (`plugin.store_list`, `plugin.registry_change`), import, install and uninstall (`plugin.import`, `plugin.install`, `plugin.uninstall`), and choose the plugin that signs visitors in (`plugin.sign_in_provider_set`). To leave these actions out, set `ARCANE_MCP_EXCLUDE_TOOLS=plugin` ([Safety](/mcp/safety/#confirmation-of-destructive-actions) names the other actions that reach a plugin).
- **SCIM** (`scim`): show the address and the token an identity provider needs (`scim.config`), and make or revoke that token (`scim.token_rotate`, which needs `ARCANE_USERNAME` and `ARCANE_PASSWORD`, and `scim.token_revoke`). The setting that turns SCIM on is `scimEnabled` of `settings.authentication_update`. The token is also in `api_key.list`: deleting it there with `api_key.delete` cuts the identity provider off, and the question says so.
- **`git_repository.credential_public_key`** gives the public key of a saved SSH credential, to register on the Git host.

### Confirmation

- Installing a plugin and running a plugin's command always ask, a first install included, because both run code written by a third party. `job.run` and `job.run_lifecycle` ask for a plugin's schedule too (a `jobId` that starts with `plugin-`). See [Safety](/mcp/safety/#confirmation-of-destructive-actions).
- The question now always shows the values that decide what is approved, however many arguments the call has: the registry and SHA-256 of a plugin, the command of `plugin.call`, the image of `container.edit`, the URL of a Git repository or a registry, and [a few more](/mcp/safety/#notes-that-come-with-a-confirmation).

### What Arcane v3.5.0 changes

- **Settings**: `settings.environment_update` refuses an environment's job intervals (`autoUpdateInterval`, `pollingInterval` and eight more). Change them with `job.schedules_update`.
- **Projects**: Arcane refuses to deploy or update the project it runs in (use `system.upgrade`), and to destroy or rename a project whose directory holds another one. `project.lifecycle` with `updateservices` leaves a service whose `pull_policy` is `never` on its local image. Compose files can use `${ARCANE_AGENT_NAME}`, the environment's name, and `${ARCANE_AGENT_IP}`, which for a remote environment is the address its agent's connection comes from.
- **GitOps**: a variable that a sync wrote and you delete stays deleted. `project.update` takes it out of the sync at once, and after an edit outside Arcane the next run does. An archived project is no longer written when its sync has `syncDirectory`.
- **Build workspace**: when a change of `build.workspace_update` fails, the ones before it are undone. It refuses to edit a file larger than the `projectWorkspaceMaxFileSizeMb` setting.
- **Images and containers**: `image.prune` removes images one by one, skips those Docker refuses and keeps Arcane's own helper images. The help now says what `until` compares (on Docker's classic image store the date the image was built, not when it was pulled) and that a base image with several tags can lose them all. `container.delete` with `volumes=true` also removes the backup policies of the named volumes it deletes.
- **Swarm**: a failed `swarm_stack.deploy` keeps the previous source, or none for a new stack. `swarm_stack.down` and `swarm_stack.force_update` on a stack with nothing to act on, and a change of a service's name or mode, are refused with 400 and the reason. `Labels` is optional when creating a config or a secret, and the lists take new sort keys.
- **Environments**: `environment.sync` also sends the plugins the manager distributes, and answers 503 with the reason when the agent cannot be reached. `environment.delete` also removes the variable providers scoped to that environment alone.
- **Notifications**: new keys `autoPriority` for ntfy, Gotify and Pushover and `insecureSkipVerify` for Matrix. For ntfy, `password: null` clears the stored password and a blank host means `ntfy.sh`.
- **Backups**: while S3 is off, retention keeps the S3 copies. The activity of a system backup that includes the manager also ends as failed when an agent could not be asked, although the manager's own backup succeeded, and that of a selection that matches no environment says so.
- **Clearer refusals**: an unknown repository ID in `git_repository.test`, `branches` and `browse_files` answers 404. A backup policy ID that is unknown or sent twice and an uploaded backup that is not a valid archive answer 400.
- **Your profile**: `auth.profile_update` takes the layout of the web interface's sidebar (`sidebarLayout`) and dashboard widgets that show a plugin.

### Private and self-signed certificates

- **`ARCANE_CA_CERT`** (`--ca-cert`) names a PEM file with the certificates to trust for Arcane, besides the system's. It lets you connect to an Arcane with a self-signed certificate or your own certificate authority without turning verification off, on Linux, macOS and Windows. See [A private or self-signed certificate](/mcp/configuration/#a-private-or-self-signed-certificate), and [Docker](/mcp/install/docker/#an-arcane-with-a-private-certificate) to mount the file.
- **`ARCANE_SKIP_TLS_VERIFY` is discouraged.** It still works, and the server now warns at startup when it is on. The server refuses to start with both settings.

### Better help and hints

- The help says whose permissions a webhook runs with: the current ones of the user or API key that created it, or that last changed the targets of a project or GitOps webhook. When that key is deleted or expires, or that user is deleted, disabled or left without the permission, `webhook.trigger` still answers accepted but the action does not run. Then set the targets of a project or GitOps webhook again with `webhook.update`, and delete any other webhook and create it again, with a key that lasts.
- A 403 that comes from Docker or a socket proxy, not from Arcane, says so instead of pointing to your Arcane permissions, with or without a reason in the answer.
- A 503 from a plugin that checks actions before they run names the plugin.

### Fixes

- The health check `arcane-mcp --probe` works when `ARCANE_MCP_HTTP_ADDR` names its port (`127.0.0.1:http`) or has an IPv6 address with a zone (`[fe80::1%eth0]:8080`). Before, it failed on a healthy server.

## v3.0.0 (2026-12-24)

The first release: an MCP server that gives an assistant every capability of [Arcane](https://github.com/getarcaneapp/arcane), the Docker management platform. The major version follows Arcane's, so there is no arcane-mcp 1.x or 2.x, nothing to upgrade from and nothing to migrate.

### Arcane version

- Made for **Arcane v3.4.2**, the release its catalog is generated from and tested against.
- An older Arcane 3.x works as far as its API allows: an action it does not have yet is refused with the release that added it. A newer one is not checked, and Arcane 2.x is not supported. A different major or minor version (3.3 or 3.5, for example) is logged as a warning at startup. See [Which Arcane versions are supported?](/mcp/faq/#which-arcane-versions-are-supported).

### What it can do

- **536 actions in 53 domains**: containers, images, Compose projects, volumes, networks, Swarm, Podman pods and quadlets, environments and agents, registries, templates, GitOps, builds, updates, backups, vulnerability scans, users, roles, settings, events and diagnostics. Each one is in the [tool reference](/mcp/reference/tools/), with its parameters and whether it changes or destroys anything.
- **Three [tool surfaces](/mcp/tool-surfaces/)** over the same actions: `dynamic` (the default: 2 tools that find and run an action, about 900 tokens), `meta` (53 tools, one per domain) and `individual` (536 tools, one per action).
- **[Live streams and long operations](/mcp/streams-and-files/)**: logs, stats, events and commands run in a container are read for a limited time and return what arrived. Image pulls, builds and deployments are followed to the end, with progress notifications for clients that ask for them.
- **[Prompts](/mcp/reference/prompts/), [resources](/mcp/reference/resources/) and [completions](/mcp/reference/completions/)**: seven step-by-step workflows, Docker state as JSON, four guides, and suggestions taken from your Arcane as you type.
- **Results and errors made to be acted on**: readable text beside the structured value, an [output schema](/mcp/reference/output-schemas/) on every tool, the Arcane permission each action needs, and errors that say what to check.

### Safety

- **Destructive actions need approval.** Without `confirm: true`, nothing runs until you accept: a client with MCP elicitation asks you directly, and any other gets a refusal that tells the model to repeat the call with `confirm: true` once you have approved it. With that argument the server asks nothing, whatever the client, and relies on the model having asked you. Some actions need approval only with the arguments that destroy or replace something. See [Safety](/mcp/safety/#confirmation-of-destructive-actions).
- **Read-only mode** removes every action that changes something, **safe mode** answers with a preview instead of running it, and **exclusions** hide chosen actions or whole domains.
- **Secrets**: previews, confirmation questions and refused calls hide credentials sent in the arguments meant for them, and `container.get` hides the variables Arcane marks as secret unless asked. Other results can contain secrets: see [What tool calls hide](/mcp/operations/security/#what-tool-calls-hide).
- **An audit record per call**, never with argument values. No telemetry, and nothing stored on disk ([Privacy](/mcp/privacy/)).

### Transports and authentication

- **stdio**, for a client that starts the server itself, and **Streamable HTTP** (`--http`), for remote or shared use, with sessions or stateless. See [HTTP deployment](/mcp/operations/http-deployment/).
- **To Arcane**: an API key, a username and password, or both. A few account operations accept only a logged-in session.
- **To the server over HTTP**: a shared bearer token, or each user's own Arcane API key as the bearer. With their own keys, users act with their own permissions in Arcane. Neither is required: with neither, anyone who reaches the address can use the server, with its own Arcane credential when it has one, so keep it on a trusted network. See [HTTP mode](/mcp/configuration/#http-mode).
- **Several Arcane instances** from one server, and an [endpoint mode](/mcp/configuration/#endpoint-mode) in which each client names its own Arcane. An HTTP server started without `ARCANE_URL` runs in that mode, open to whoever reaches it.
- **HTTP hardening**: TLS on the listener or a unix socket, allowed hosts and origins, limits on keys, sessions, requests and failed authentications, and health and readiness probes.

### Clients

[Client setup](/mcp/install/clients/) has the entries for Claude Desktop, Claude Code, VS Code, Cursor, Windsurf, Zed, Cline, Continue, LM Studio, Kiro, Gemini CLI, Codex, JetBrains AI Assistant and Goose. Any other client that speaks MCP over stdio or Streamable HTTP can use the server too.

### Packages

- The release is built as static binaries for Linux, macOS and Windows on amd64 and arm64, a container image for `linux/amd64` and `linux/arm64`, a Claude Desktop extension, an agent plugin that runs the image, and packages for npm, PyPI, NuGet, Homebrew and winget.
- [Installation](/mcp/install/overview/) compares the channels and says how to use each one. [winget](/mcp/install/winget/) follows later: its first version has to be merged by Microsoft's reviewers.
- On PyPI and NuGet the package is `jmrplens-arcane-mcp`. The PyPI project named `arcane-mcp` is an unrelated one.
- The release files come with a signed `checksums.txt`, an SBOM per binary and build provenance. See [Verifying a release](/mcp/operations/security/#verifying-a-release).

### Known limits

- Some writes that can stop a service or lose data run without asking, `container.exec` and `project.export` with `stopProject` among them.
- A manual `updater.run` also updates containers kept out of automatic updates, as Arcane does. Its confirmation says so, and `automatic: true` leaves them alone.
- Streams are read for at most 120 seconds, and downloads are capped at 4 MiB, a limit you can change.
- An account that requires a second factor cannot log in through the server: use an API key.
- No real model has been measured with the [evaluation](/mcp/testing/model-evaluation/) corpus yet.

[Known limits](/mcp/known-limits/) has the full list.

## How releases are recorded

This page is written by hand, in English and Spanish, and the GitHub release notes are generated.

- **Here**, every change you would notice (a new capability, a new setting, a different default, something that now stops the server at startup, a fix to behaviour you could see) is added under **Unreleased** in the same change that makes it. When a version is tagged, that section gets the version number and date as its heading (`## v3.0.0 (2026-12-24)`), and a new empty **Unreleased** starts above it; the release workflow refuses a tag whose version has no such section in either language. Changes that ask something of you (a setting renamed, a value now refused) go under a **Behaviour changes** heading at the top of the release's section.
- **On GitHub**, each release's notes are generated from the commit messages, grouped into features, fixes, security and documentation, with the assets and how to verify them.

Why both: the generated notes are complete but follow commits, which also cover tests, CI and internal work, and they are in English only. This site is bilingual, and someone deciding whether to upgrade needs a short summary by capability and a clear list of what they must change, which only a person can write well. The two are kept apart so that neither has to compromise.
