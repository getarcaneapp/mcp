// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package s3destination

import "github.com/jmrplens/arcane-mcp/v3/internal/toolutil"

// Actions of other domains that put a destination to use in a backup policy.
// A domain package imports no other one, so their IDs are written here.
const (
	actionBackupPoliciesUpdate     = "backup.policies_update"
	actionVolumeBackupPolicyUpdate = "volume_backup.policy_update"
)

// Example values the examples share, with the shapes Arcane v3.6.0 uses
// (backend/internal/destination, backend/pkg/remotestore, backend/pkg/s3/s3.go,
// types/backup.go): a destination ID is a random version 4 UUID
// (database.BaseModel BeforeCreate, uuid.New), the same one the backup
// domain's examples use, an endpoint is a host with an optional port
// (ValidateEndpoint, the scheme comes from useSsl), the access key pair is
// the one AWS documents as an example, the SFTP host key is the public one
// GitHub publishes, and times are RFC 3339 as the destination's createdAt is
// serialized. None is a real instance or credential.
const (
	exampleDestinationID = "b6e2d0f4-1a3c-4e8b-9d27-5f80c4a1e963"
	exampleName          = "Offsite MinIO"
	exampleEndpoint      = "minio.example.com:9000"
	exampleBucket        = "arcane-backups"
	exampleRegion        = "us-east-1"
	exampleAccessKeyID   = "AKIAIOSFODNN7EXAMPLE"
	exampleSigningKey    = "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"
	exampleNewAccessKey  = "AKIAI44QH8DHBEXAMPLE"
	exampleNewSigningKey = "je7MtGbClwBF/2Zp9Utk/h3yCo8nvbEXAMPLEKEY"
	examplePrefix        = "arcane/production"
	exampleCreatedAt     = "2026-03-14T09:26:53Z"
	exampleUpdatedAt     = "2026-05-02T17:40:11Z"
	exampleSFTPType      = "sftp"
	exampleSFTPServer    = "nas.example.com:22"
	exampleSFTPUser      = "arcane-backup"
	exampleSFTPPassword  = "correct-horse-battery-staple"
	exampleSFTPFolder    = "/srv/backups/arcane"
	exampleHostKey       = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl"
	exampleOAuthClient   = "407408718192.apps.googleusercontent.com"
	exampleOAuthKey      = "GOCSPX-example-client-secret"
)

// Where an accessKeyId comes from: no action of the catalog issues it.
const (
	accessKeySource   = "issued by the S3 provider with the bucket's credentials, the account's name on the SFTP server, or the OAuth client ID from the Google Cloud console"
	oauthClientSource = "the client ID of an OAuth client in the Google Cloud console"
)

// Notes on the connection settings, shared by create, update, the two tests
// and sync (backend/pkg/remotestore/configuration.go: Normalized, Validate,
// sftp.go and drive.go, for s3 backend/pkg/s3/s3.go: Normalized, Validate,
// ValidateEndpoint, EndpointURL, newClient, RusticEnvironment, and the
// s3_destinations table, whose name column is UNIQUE).
const (
	nameNote           = "Display name shown when picking a destination for backups, unique among the destinations (a name in use fails with 400). Surrounding spaces are trimmed and an empty or blank name is refused."
	typeNote           = "Kind of storage: s3 (an S3-compatible bucket), sftp (a folder on an SSH server) or google_drive (a folder in a Google account). An Arcane older than v3.6.0 has S3 only and refuses this parameter (422)."
	typeDefaultSuffix  = " Left out, it is s3."
	bucketNote         = "Name of a bucket that already exists on the S3 service, needed for s3 only. Arcane never creates it, so the connection test fails without it."
	endpointNote       = "For s3: host, with an optional port, of an S3-compatible service such as MinIO or Ceph. Leave it out for AWS S3. An http:// or https:// prefix is replaced by the scheme useSsl picks, and any other scheme, credentials, a query or a fragment in it are refused. storage.googleapis.com with useSsl true gets the signing Google Cloud Storage needs. The backup helper containers on the Docker host must reach it too, not only Arcane. For sftp: host of the SSH server, with an optional port (22 when left out) and no scheme, required. google_drive does not use it."
	regionNote         = "Region of the bucket, such as eu-west-1. Required for AWS S3 (s3 with no endpoint). With an endpoint it may be empty, and Arcane then signs requests for us-east-1. sftp and google_drive do not use it."
	accessKeyIDNote    = "For s3: access key ID of credentials allowed to read, write, list and delete objects in the bucket, paired with secretAccessKey. For sftp: the username. For google_drive: the Google OAuth client ID."
	hostKeyNote        = "Public host key of the SFTP server, type and key as in known_hosts (ssh-ed25519 AAAA...). When set, a server that shows another key is refused with 400. For sftp only, and not a secret. An Arcane older than v3.6.0 refuses this parameter (422)."
	prefixNote         = "Folder under which Arcane keeps its backup repositories and writes the connection test file: inside the bucket for s3, on the server for sftp, in the Google account for google_drive. For sftp a leading slash makes it an absolute path, and without one it starts at the folder the user logs in to. Any other slash around it is dropped, and sftp and google_drive create a missing folder. Left out or empty, the root of the bucket, that login folder or the root of the Google account is used."
	useSslNote         = "For s3 only: true reaches the endpoint over https, false over plain http. It only matters with an endpoint: AWS S3 without one is always reached over https. Left out, it is false."
	forcePathStyleNote = "For s3 only: true puts the bucket in the request path, as MinIO and most self-hosted services need. false uses virtual-hosted style (the bucket as a subdomain of the endpoint), the AWS S3 default. Left out, it is false."
	signInNote         = "Required. For s3: secret access key paired with accessKeyId. For sftp: the user's password, or a private key in PEM or OpenSSH format without a passphrase. For google_drive: the secretAccessKey that `s3_destination.authorize` returns once the sign-in is finished, not the OAuth client secret."
	hostKeySeenSuffix  = " Left out or empty, the key the server shows during the connection test is trusted"
)

// What a person must know before the Google Drive sign-in, since afterwards
// the credential exists: in the usage, for before the first call, and in the
// next steps of its answer, which every surface shows with the code.
const (
	authorizeAnswer  = "a lasting credential to the files Arcane makes in their Google account, it passes through this conversation, and they can connect Google Drive in Arcane's own web page instead"
	authorizeWarning = "Before the first call, tell the user that the answer of the last one is " + authorizeAnswer + "."
)

// connectionFields are the settings whose change needs the secret again
// (remotestore.ConnectionFieldsEqual). An SFTP folder is one, since the test
// creates it, and an S3 or Google Drive one is not.
const connectionFields = "type, endpoint, bucket, region, accessKeyId, hostKey, useSsl, forcePathStyle or, for sftp, prefix"

// Notes specific to s3_destination.update, a PATCH that changes only the
// fields sent (backend/internal/destination/handler.go update:
// SubmittedFields, MergeRemoteDestination, TestRemoteDestination before
// saving, service.go UpdateRemoteDestination: the fresh-secret rule and the
// in-use lock of remotestore.SameLocation, which also asks remote
// environments).
const (
	keptSuffix            = " Left out, the stored value is kept."
	secretSuffix          = " Changing it needs secretAccessKey in the same call (400 otherwise)."
	lockedSuffix          = " It cannot change while the destination is in use here or on a remote environment, nor while a remote environment cannot be asked (see `s3_destination.usage`)."
	updateRotationNote    = "New secret of the destination: an S3 secret access key, an SFTP password or private key, or what `s3_destination.authorize` returned. Left out or empty, the stored one is kept, which is allowed only while the connection keeps its stored values: changing " + connectionFields + " without it fails with 400. Stored encrypted, never returned."
	updateClearedEndpoint = "Host, with an optional port, of the S3-compatible service or SFTP server, with the same rules as on `s3_destination.create`. For s3 an empty string clears it, turning the destination into AWS S3, which then needs a region." + keptSuffix
	updatePrefixNote      = "Folder under which Arcane keeps its backup repositories, with the same rules as on `s3_destination.create`. An empty string moves it to the root of the bucket or Google account, or to the SFTP user's login folder. For sftp, changing it needs secretAccessKey in the same call." + keptSuffix
	updateHostKeyNote     = hostKeyNote + keptSuffix + " When the server's key was replaced, send an empty string: the key the server shows now is saved. Check that key with the server's owner first." + secretSuffix
)

// Notes specific to s3_destination.test, whose body is optional: with none
// the saved settings are tested, while a body is a whole configuration that
// is not merged with the saved one (service.go TestRemoteDestination:
// destinationConfiguration of the body alone, the stored secret only for an
// empty one with the same connection fields).
const (
	testNeededSuffix   = " Needed once any setting is sent, as the saved value is not used then."
	testOptionalSuffix = " Left out while other settings are sent, it counts as empty, not as the saved value."
	testFalseSuffix    = " Left out while other settings are sent, it counts as false, not as the saved value."
	testTypeSuffix     = " Left out while other settings are sent, it counts as s3, not as the saved value."
	testSecretNote     = "Secret to test with: an S3 secret access key, an SFTP password or private key, or what `s3_destination.authorize` returned. Left out or empty, the stored secret is used, which is allowed only while the connection equals the saved one: another " + connectionFields + " fails with 400. Nothing is stored."
	testNameNote       = "Display name, only checked to be non-empty since the test saves nothing."
	reachNote          = "A passing test proves only that Arcane reaches the destination. For s3, backups run in helper containers on the Docker host, which must reach the endpoint too. For sftp and google_drive, Arcane passes the data on to those containers itself, so it must run as a container of the Docker it manages or directly on that host: otherwise the test passes and every backup fails with failed to find Arcane's network for Rustic."
)

// overlay refines the generated declarations of the s3_destination domain: discovery
// hints, narrative, and handlers for actions with behavior of their own.
var overlay = toolutil.Overlay{
	ActionList: {
		Usage: "Paged list of the saved remote destinations for backups (S3-compatible buckets and, since Arcane v3.6.0, SFTP servers and Google Drive folders), manager-wide, not per environment. " +
			"search matches name, endpoint, bucket, region and prefix, start/limit page it (limit defaults to 20, at most 100, -1 for all). " +
			"Each item's id is the s3DestinationId that the backup, volume_backup and project_backup actions and their policies take, and type (s3, sftp or google_drive) says what it is. " +
			"Secrets are never returned, only secretConfigured. For the whole list sorted by name without paging use s3_destination.options.",
		Aliases:        []string{"list sftp destinations", "list remote backup destinations"},
		RelatedActions: []string{ActionGet, ActionOptions, ActionCreate},
		Params: map[string]toolutil.ParamNote{
			"search": {Description: "Substring matched against name, endpoint, bucket, region and prefix (not type nor accessKeyId). Empty lists every destination.", Example: "minio"},
			"sort":   {Description: "Field to sort by: name, type (since Arcane v3.6.0), endpoint, bucket, region, accessKeyId, prefix, useSsl, forcePathStyle or createdAt. Any other value, updatedAt included, leaves the order by id, which is arbitrary.", Example: "createdAt"},
			"limit":  {Description: "Page size, default 20 and at most 100 (a larger value gives 100). -1 returns every destination in one page."},
		},
		Example:   map[string]any{"search": "minio", "sort": "createdAt", "order": "desc"},
		NextSteps: []string{"Pass an item's id as s3DestinationId to `backup.create`, `volume_backup.create` or `project_backup.create`, or to a policy (`backup.policies_update`, `volume_backup.policy_update`, `project_backup.policies_update`) to store backups there.", "Pass an item's id as id to `s3_destination.test` to check its credentials still work."},
	},
	ActionOptions: {
		Usage: "Returns every saved remote destination (S3, SFTP or Google Drive) as a plain array sorted by name, with no search or paging: use it to pick an " +
			"s3DestinationId for a backup or a backup policy. Secrets are never returned, only secretConfigured. Use s3_destination.list to search or page.",
		RelatedActions: []string{ActionList, actionBackupPoliciesUpdate, actionVolumeBackupPolicyUpdate, "project_backup.policies_update"},
		NextSteps:      []string{"Pass an item's id as s3DestinationId to `backup.create`, `volume_backup.create` or `project_backup.create`, or to a policy (`backup.policies_update`, `backup.volume_config_update`, `backup.project_config_update`, `volume_backup.policy_update`, `project_backup.policies_update`) to store backups on that destination."},
	},
	ActionGet: {
		Usage: "id from s3_destination.list or s3_destination.options. Returns the destination's settings " +
			"(name, type, endpoint, bucket, region, accessKeyId, hostKey, prefix, useSsl, forcePathStyle), createdAt, updatedAt and secretConfigured. " +
			"The secret (S3 secret access key, SFTP password or key, Google sign-in) is never returned. An unknown id fails with 404.",
		RelatedActions: []string{ActionList, ActionUpdate, ActionUsage},
		Params: map[string]toolutil.ParamNote{
			"id": {Description: "ID of the remote destination, from `s3_destination.list` or `s3_destination.options` (the id of an item).", Example: exampleDestinationID},
		},
		Example:   map[string]any{"id": exampleDestinationID},
		NextSteps: []string{"To change it, send only the fields to change to `s3_destination.update`, with secretAccessKey as well when one of these changes: " + connectionFields + "."},
	},
	ActionCreate: {
		Usage: "Saves a new manager-wide remote destination for backups: type s3 (the default), or since Arcane v3.6.0 sftp or google_drive. Arcane first runs the connection test (writes, reads back and deletes a temporary file under the prefix) " +
			"and refuses to save with 400 and the reason if it fails. name must be unique (a name in use fails with 400), and accessKeyId and secretAccessKey are always needed. " +
			"s3: bucket, which must already exist and be writable from Arcane, and region unless endpoint is set. Omit endpoint for AWS S3, set it with forcePathStyle true for MinIO-style servers. " +
			"sftp: endpoint is the server, accessKeyId the username, secretAccessKey the password or private key, prefix the folder, and the server's hostKey is saved when left out. " +
			"google_drive: accessKeyId is the Google OAuth client ID and secretAccessKey what s3_destination.authorize returns. " +
			"useSsl and forcePathStyle are false when left out. " +
			"Returns the destination with its id and secretConfigured (never the secret), and the change is then pushed to remote environments in the background: sftp and google_drive destinations only to agents on Arcane v3.6.0 or newer.",
		Aliases:        []string{"add s3 bucket", "configure s3 backup storage", "add sftp backup destination", "add google drive backup destination"},
		RelatedActions: []string{ActionTestConfiguration, ActionAuthorize, ActionList, actionBackupPoliciesUpdate, actionVolumeBackupPolicyUpdate},
		Params: map[string]toolutil.ParamNote{
			"name":            {Description: nameNote, Example: exampleName},
			"type":            {Description: typeNote + typeDefaultSuffix, Example: exampleSFTPType},
			"bucket":          {Description: bucketNote, Example: exampleBucket},
			"endpoint":        {Description: endpointNote, Example: exampleEndpoint},
			"region":          {Description: regionNote, Example: exampleRegion},
			"accessKeyId":     {Description: accessKeyIDNote, Example: exampleAccessKeyID, ExternalID: accessKeySource},
			"secretAccessKey": {Description: signInNote + " Stored encrypted and never returned: answers show only secretConfigured."},
			"hostKey":         {Description: hostKeyNote + hostKeySeenSuffix + " and saved.", Example: exampleHostKey},
			"prefix":          {Description: prefixNote, Example: examplePrefix},
			"useSsl":          {Description: useSslNote},
			"forcePathStyle":  {Description: forcePathStyleNote},
		},
		Example: map[string]any{
			"name": exampleName, "endpoint": exampleEndpoint, "bucket": exampleBucket, "region": exampleRegion,
			"accessKeyId": exampleAccessKeyID, "secretAccessKey": exampleSigningKey, "prefix": examplePrefix, "useSsl": true, "forcePathStyle": true,
		},
		NextSteps: []string{
			"Pass the returned id as s3DestinationId to a policy (`backup.policies_update`, `volume_backup.policy_update`, `project_backup.policies_update`) or to a backup (`backup.create`, `volume_backup.create`, `project_backup.create`) to start storing backups there.",
			"For an sftp destination saved without hostKey, compare the returned hostKey with the server's own: Arcane trusted the key it was shown.",
		},
	},
	ActionUpdate: {
		Usage: "Partial update of a saved destination by id (from s3_destination.list): only the fields sent change, and an empty string sent for endpoint, prefix or hostKey clears it. " +
			"Changing " + connectionFields + " needs secretAccessKey in the same call (400 re-enter the secret access key, password or sign-in otherwise), " +
			"name and the prefix of an s3 or google_drive destination change without it. Every update first runs the connection test on the resulting settings (it writes, reads back and deletes a probe file), " +
			"so even a rename fails with 400 while the destination is unreachable. type, endpoint, bucket, region and prefix, and for sftp and google_drive accessKeyId and the Google account, cannot change while the destination is in use, " +
			"on this instance or on any remote environment, or while a remote environment cannot be asked (400). " +
			"When an SFTP server's key was replaced, send hostKey empty with secretAccessKey to save the new one. " +
			"A name in use fails with 400 and an unknown id with 404. Returns the updated destination, and the change is then pushed to remote environments in the background.",
		Aliases:        []string{"rotate s3 access key", "change sftp password", "accept new sftp host key"},
		RelatedActions: []string{ActionGet, ActionTest, ActionUsage, ActionAuthorize, ActionList},
		// A secretAccessKey replaces a stored secret no action reads back
		// (service.go UpdateRemoteDestination encrypts the new one over the
		// old), as registry.update's token and podman_secret.update's
		// value do (D10). An empty one keeps the stored secret, but the
		// rule cannot tell "" from a value, so it asks whenever one is
		// passed.
		Destructive:     new(true),
		DestructiveWhen: []toolutil.DestructiveCondition{{Param: "secretAccessKey", Present: true}},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "A non-empty secretAccessKey replaces the stored secret, which no action can read back. An empty one keeps the stored secret.",
		},
		Params: map[string]toolutil.ParamNote{
			"id":              {Description: "ID of the remote destination to change, from `s3_destination.list`.", Example: exampleDestinationID},
			"name":            {Description: nameNote + keptSuffix, Example: exampleName},
			"type":            {Description: typeNote + keptSuffix + secretSuffix + lockedSuffix, Example: exampleSFTPType},
			"bucket":          {Description: bucketNote + keptSuffix + secretSuffix + lockedSuffix, Example: exampleBucket},
			"endpoint":        {Description: updateClearedEndpoint + secretSuffix + lockedSuffix, Example: exampleEndpoint},
			"region":          {Description: regionNote + keptSuffix + secretSuffix + lockedSuffix, Example: exampleRegion},
			"accessKeyId":     {Description: accessKeyIDNote + keptSuffix + secretSuffix + " For sftp and google_drive it also cannot change while the destination is in use.", Example: exampleNewAccessKey, ExternalID: accessKeySource},
			"secretAccessKey": {Description: updateRotationNote},
			"hostKey":         {Description: updateHostKeyNote, Example: exampleHostKey},
			"prefix":          {Description: updatePrefixNote + lockedSuffix, Example: examplePrefix},
			"useSsl":          {Description: "For s3 only: true reaches the endpoint over https, false over plain http (AWS S3 without an endpoint is always https)." + keptSuffix + secretSuffix},
			"forcePathStyle":  {Description: "For s3 only: true puts the bucket in the request path, as MinIO needs, false uses virtual-hosted style." + keptSuffix + secretSuffix},
		},
		Example:   map[string]any{"id": exampleDestinationID, "accessKeyId": exampleNewAccessKey, "secretAccessKey": exampleNewSigningKey},
		NextSteps: []string{"Remote environments get the change in the background and a failure there is only logged: `environment.sync` pushes it to one environment again."},
	},
	ActionAuthorize: {
		// remotestore.StartGoogleDriveSignIn and FinishGoogleDriveSignIn
		// (backend/pkg/remotestore/drive.go at Arcane v3.6.0): Google's
		// device sign-in with the scope drive.file.
		Usage: "Signs in to Google Drive for a destination of type google_drive. " + authorizeWarning + " " +
			"The sign-in takes two calls with accessKeyId (the Google OAuth client ID) and secretAccessKey (its client secret). " +
			"The first returns userCode and verificationUrl for a person to open, and deviceCode. " +
			"The second, sent with deviceCode, waits up to 20 seconds and returns only deviceCode while the person has not finished (call again), or a secretAccessKey. " +
			"That secretAccessKey is a lasting credential to the files Arcane makes in the Google account: pass it unchanged to s3_destination.create or s3_destination.update, and do not repeat it anywhere else, answers to the user included. " +
			"Arcane saves nothing here. Wrong client values, a code that expired and a refused sign-in fail with 400 and Google's reason. " +
			"The OAuth client must be of the type for TVs and limited input devices, in a Google Cloud project with the Google Drive API enabled.",
		Aliases:        []string{"sign in to google drive", "connect google drive for backups"},
		RelatedActions: []string{ActionCreate, ActionUpdate, ActionTestConfiguration},
		Params: map[string]toolutil.ParamNote{
			"accessKeyId":     {Description: "Client ID of the Google OAuth client, the accessKeyId the destination is saved with afterwards.", Example: exampleOAuthClient, ExternalID: oauthClientSource},
			"secretAccessKey": {Description: "Client secret of the same Google OAuth client, the same in both calls. It is not the secretAccessKey this action returns."},
			"deviceCode":      {Description: "The deviceCode the first call returned, to finish that sign-in once the person has entered userCode on the Google page. Left out, a new sign-in starts."},
		},
		Example: map[string]any{"accessKeyId": exampleOAuthClient, "secretAccessKey": exampleOAuthKey},
		NextSteps: []string{
			"After the first call, give the person verificationUrl and userCode together with this warning: once they finish the sign-in, the next answer is " + authorizeAnswer + ".",
			"Once they have agreed and entered the code, call `s3_destination.authorize` again with the same values and deviceCode. An answer with only deviceCode means not yet: call it again.",
			"With the returned secretAccessKey, save the destination with `s3_destination.create` (type google_drive and the same accessKeyId), or renew a saved one with `s3_destination.update`. Do not show the value.",
		},
	},
	ActionTestConfiguration: {
		Usage: "Tests settings that are not saved yet, with the same body as s3_destination.create (secretAccessKey required). Arcane saves nothing, " +
			"but it writes, reads back and deletes a temporary .arcane-connection-test-* file under the prefix (a failed cleanup can leave it behind, and for sftp and google_drive a missing folder is created and stays), " +
			"so it counts as a change like s3_destination.test. A failed test answers 400 with the reason. " +
			"For sftp the answer holds the hostKey the server showed: check it and send it to s3_destination.create. " +
			reachNote + " To test a saved destination use s3_destination.test.",
		Aliases:        []string{"test sftp login", "read sftp host key"},
		RelatedActions: []string{ActionCreate, ActionTest, ActionAuthorize},
		Params: map[string]toolutil.ParamNote{
			"name":            {Description: testNameNote, Example: exampleName},
			"type":            {Description: typeNote + typeDefaultSuffix, Example: exampleSFTPType},
			"bucket":          {Description: bucketNote, Example: exampleBucket},
			"endpoint":        {Description: endpointNote, Example: exampleEndpoint},
			"region":          {Description: regionNote, Example: exampleRegion},
			"accessKeyId":     {Description: accessKeyIDNote, Example: exampleAccessKeyID, ExternalID: accessKeySource},
			"secretAccessKey": {Description: signInNote + " Used for this test only: nothing is stored."},
			"hostKey":         {Description: hostKeyNote + hostKeySeenSuffix + " and returned.", Example: exampleHostKey},
			"prefix":          {Description: prefixNote, Example: examplePrefix},
			"useSsl":          {Description: useSslNote},
			"forcePathStyle":  {Description: forcePathStyleNote},
		},
		Example: map[string]any{
			"name": "Office NAS", "type": exampleSFTPType, "endpoint": exampleSFTPServer, "accessKeyId": exampleSFTPUser,
			"secretAccessKey": exampleSFTPPassword, "prefix": exampleSFTPFolder,
		},
		NextSteps: []string{"The settings work but nothing is saved: save them with `s3_destination.create`, which runs the same test again before storing them."},
	},
	ActionUsage: {
		Usage: "id from s3_destination.list. Returns inUse true when this Arcane instance holds a backup policy with S3 enabled (remote copies, whatever the destination's type) on this destination " +
			"(system, volume or project, global or per volume or project, enabled or not), or a system, volume or project backup that has a copy stored on it or is still running towards it. " +
			"It checks only this instance, while s3_destination.delete and a change of where the destination stores backups in s3_destination.update " +
			"also ask every remote environment, so they can still be refused with inUse false. An unknown id answers inUse false, not 404.",
		Aliases:        []string{"is s3 destination in use"},
		RelatedActions: []string{ActionDelete, "backup.policies_get", "backup.volume_config_get", "backup.project_config_get", "volume_backup.policy_get", "project_backup.policies_get"},
		Params: map[string]toolutil.ParamNote{
			"id": {Description: "ID of the remote destination, from `s3_destination.list`. Arcane does not check that it exists: an unknown id answers inUse false, not 404.", Example: exampleDestinationID},
		},
		Example: map[string]any{"id": exampleDestinationID},
		NextSteps: []string{
			"While inUse is true, set s3Enabled false in the policies that use the destination (`backup.policies_update`, `backup.volume_config_update`, `backup.project_config_update`, `volume_backup.policy_update`, `project_backup.policies_update`).",
			"Then delete the backups stored on it (`backup.delete`, `volume_backup.delete`, `project_backup.delete`) before `s3_destination.delete`.",
		},
	},
	ActionDelete: {
		Usage: "Deletes a saved destination by id (from s3_destination.list): only Arcane's record and its stored credentials, the files in the bucket or folder stay. " +
			"Refused with 409 while the destination is in use on this instance (see s3_destination.usage) or on any remote environment, " +
			"and while a remote environment cannot be asked (an offline agent blocks it). Set s3Enabled false in the policies and remove the backups stored there first. " +
			"An unknown id fails with 404. Remote environments then drop their copy in the background. " +
			"Since Arcane v3.3.0, localOnly true removes a destination whose storage is gone without contacting it: the backups stored there need not be removed first, and instead every backup record with no local copy is deleted, here and on every remote environment, and the others keep only their local copy. " +
			"It is still refused with 409 while a backup policy uses the destination or a backup to it is running, and when a remote environment cannot be asked (environments asked before it have already dropped their records). An Arcane older than v3.3.0 ignores localOnly and deletes as without it.",
		Aliases:        []string{"remove s3 bucket", "remove sftp destination"},
		RelatedActions: []string{ActionUsage, ActionList, actionBackupPoliciesUpdate, actionVolumeBackupPolicyUpdate},
		// ForgetRemoteDestination (backend/internal/destination/service.go
		// at Arcane v3.6.0, #5281): with localOnly the remote-only rows of
		// system_backup_runs, volume_backups and project_backups are
		// deleted and the rest lose their reference, after each remote
		// environment did the same.
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "Arcane's record of this remote destination and its stored credentials are deleted, and remote environments drop their copy. The files in the bucket or folder stay. With localOnly true, every backup record kept only on this destination is deleted too, here and on every remote environment, and those backups can no longer be restored from Arcane.",
		},
		Params: map[string]toolutil.ParamNote{
			"id":        {Description: "ID of the remote destination to delete, from `s3_destination.list`. An unknown id answers 404.", Example: exampleDestinationID},
			"localOnly": {Description: "Since Arcane v3.3.0: true removes the destination without contacting its bucket or server, for one that is gone. Backup records with no local copy are deleted, here and on every remote environment, and the others keep only their local copy. False or left out refuses while backups are stored there.", Example: true},
		},
		Example:     map[string]any{"id": exampleDestinationID},
		NoNextSteps: "The answer is only a confirmation message: Arcane's record is gone, the files in the bucket or folder stay, and Arcane pushes the change to remote environments itself.",
	},
	ActionTest: {
		Usage: "With only id, tests the saved settings with the stored secret: Arcane writes, reads back and deletes a temporary .arcane-connection-test-* file under the prefix, and saves nothing. " +
			"To test changed settings before s3_destination.update, send them with the id: a body is a whole configuration, not a patch, so every setting left out counts as empty " +
			"(nothing is merged with the saved settings, and a type left out counts as s3), and name, accessKeyId and what the type needs (see s3_destination.create) must be sent. " +
			"secretAccessKey may be left out to reuse the stored secret only while the rest of the connection equals the saved one (400 otherwise), for sftp hostKey and prefix included. " +
			"The answer holds the SFTP server's hostKey only when settings were sent. " +
			"An unknown id fails with 404 and a failed test with 400 and the reason. " +
			reachNote,
		Aliases:        []string{"check s3 credentials", "check sftp destination"},
		RelatedActions: []string{ActionTestConfiguration, ActionGet, ActionUpdate},
		Params: map[string]toolutil.ParamNote{
			"id":              {Description: "ID of the saved remote destination, from `s3_destination.list`. With no other parameter its saved settings are tested with its stored secret.", Example: exampleDestinationID},
			"name":            {Description: testNameNote + testNeededSuffix, Example: exampleName},
			"type":            {Description: typeNote + testTypeSuffix, Example: exampleSFTPType},
			"bucket":          {Description: bucketNote + testOptionalSuffix, Example: exampleBucket},
			"endpoint":        {Description: endpointNote + testOptionalSuffix, Example: exampleEndpoint},
			"region":          {Description: regionNote + testOptionalSuffix, Example: exampleRegion},
			"accessKeyId":     {Description: accessKeyIDNote + testNeededSuffix, Example: exampleAccessKeyID, ExternalID: accessKeySource},
			"secretAccessKey": {Description: testSecretNote},
			"hostKey":         {Description: hostKeyNote + testOptionalSuffix, Example: exampleHostKey},
			"prefix":          {Description: prefixNote + testOptionalSuffix, Example: examplePrefix},
			"useSsl":          {Description: "For s3 only: true reaches the endpoint over https, false over plain http (AWS S3 without an endpoint is always https)." + testFalseSuffix},
			"forcePathStyle":  {Description: "For s3 only: true puts the bucket in the request path, as MinIO needs, false uses virtual-hosted style." + testFalseSuffix},
		},
		Example:   map[string]any{"id": exampleDestinationID},
		NextSteps: []string{"A test of changed settings saved nothing: store them with `s3_destination.update`, which tests them again first."},
	},
	ActionSync: {
		Usage: "Agent-side endpoint a manager uses to push its remote destinations, run on the instance this server calls. The list REPLACES the destinations there: " +
			"a listed id is created or overwritten (left as it is when nothing differs), and every destination not listed is deleted unless " +
			"s3_destination.delete would refuse it (in use), in which case it is kept and the call answers 400 after the rest is applied. " +
			"Items are applied one by one without a transaction: one that fails validation (id, name, accessKeyId, secretAccessKey and what its type needs, as in s3_destination.create) " +
			"or saving (a name another id holds) stops the call with the earlier items saved and nothing deleted. " +
			"No connection test runs, and nothing is pushed on to remote environments. To push a manager's destinations to an agent use environment.sync instead.",
		RelatedActions: []string{"environment.sync", ActionList},
		ConfirmNote: &toolutil.ConfirmNote{
			Text: "Every remote destination of this instance whose id is not listed is deleted unless it is in use, and each listed id overwrites the destination stored under it, secret included.",
		},
		Params: map[string]toolutil.ParamNote{
			"destinations":                    {Description: "The complete set of remote destinations the Arcane instance this server talks to must hold afterwards. Every destination not listed is deleted (an empty array or null deletes them all), except one still in use there. An item that fails validation or saving stops the call with the items before it already saved and nothing deleted."},
			"destinations[].id":               {Description: "ID the destination keeps, the manager's id from `s3_destination.list` run on the manager. An existing id is overwritten, a new one is created with it. Must not be empty.", Example: exampleDestinationID},
			"destinations[].createdAt":        {Description: "Creation time to store, RFC 3339, the manager's createdAt. Left out or the zero time 0001-01-01T00:00:00Z keeps the stored one, and a new destination then gets the time of the call.", Example: exampleCreatedAt},
			"destinations[].updatedAt":        {Description: "The manager's updatedAt, RFC 3339. It is never stored: a value different from the stored one only marks the destination as changed, and a new or changed destination is saved with the time of the call as its updatedAt. As that time never equals the manager's value, a destination sent with updatedAt is written again on every sync.", Example: exampleUpdatedAt},
			"destinations[].name":             {Description: "Display name, unique among the destinations of this instance: a name another id holds stops the call. Surrounding spaces are trimmed and a blank name is refused.", Example: exampleName},
			"destinations[].type":             {Description: typeNote + typeDefaultSuffix, Example: exampleSFTPType},
			"destinations[].bucket":           {Description: "Name of the bucket on the S3 service, as the manager stores it, needed for s3 only. Sync runs no connection test, so it is not checked here.", Example: exampleBucket},
			"destinations[].endpoint":         {Description: endpointNote, Example: exampleEndpoint},
			"destinations[].region":           {Description: regionNote, Example: exampleRegion},
			"destinations[].accessKeyId":      {Description: accessKeyIDNote, Example: exampleAccessKeyID, ExternalID: accessKeySource},
			"destinations[].secretAccessKey":  {Description: "The destination's secret in plain text, as the manager decrypts it to send it: an S3 secret access key, an SFTP password or private key, or what `s3_destination.authorize` returned. Must not be empty. Stored encrypted on this instance."},
			"destinations[].secretConfigured": {Description: "Read-only flag of Arcane's answers, whether a secret is stored. Ignored here: the secretAccessKey sent is what is stored."},
			"destinations[].hostKey":          {Description: hostKeyNote + " Sync asks the server for nothing: left out, none is stored, and backups then fail until one is saved.", Example: exampleHostKey},
			"destinations[].prefix":           {Description: prefixNote, Example: examplePrefix},
			"destinations[].useSsl":           {Description: useSslNote},
			"destinations[].forcePathStyle":   {Description: forcePathStyleNote},
		},
		Example: map[string]any{"destinations": []any{map[string]any{
			"id": exampleDestinationID, "createdAt": exampleCreatedAt, "updatedAt": exampleUpdatedAt, "name": exampleName,
			"endpoint": exampleEndpoint, "bucket": exampleBucket, "region": exampleRegion, "accessKeyId": exampleAccessKeyID,
			"secretAccessKey": exampleSigningKey, "prefix": examplePrefix, "useSsl": true, "forcePathStyle": true,
		}}},
		NoNextSteps: "The answer is only a confirmation message: the instance now holds exactly the destinations sent, and nothing else follows.",
	},
}

// Specs returns the s3_destination domain's catalog actions.
func Specs() []toolutil.ActionSpec {
	return overlay.MustApply(generatedSpecs())
}
