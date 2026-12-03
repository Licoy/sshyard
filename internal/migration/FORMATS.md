# Import format scope

Parsers read exports locally without executing registry files, connecting to a host,
following directory symlinks, or opening private-key paths; credential bytes remain
in memory and are excluded from JSON/YAML serialization.

`Read` limits selected input to 1,024 unique regular files, 32 MiB total and 10,000
SSH entries and 10,000 diagnostics; a file error rejects the batch; non-SSH rows and unsupported options
produce machine-readable diagnostics; unknown or damaged schemas fail explicitly.
A directory contributes only its relative subdirectory path to group names.
An INI line is a section only when it is all `[name]` without `=`, so a key may
start with `[`; any other line without `=` is skipped instead of failing its file.
Characters are checked in the fields imported, never in the rest of a file:
names, addresses and users are trimmed, a control character makes the entry
invalid and a U+FFFD is a warning. An invalid entry starts unselected in the
preview so it does not hold back the others.

Exports of Xshell, SecureCRT, MobaXterm, PuTTY, Remmina, mRemoteNG and WinSCP that are
neither UTF-8 nor UTF-16 with a byte order mark are in a legacy code page: the
one chosen in the preview, else the first that decodes them cleanly among the
Windows ANSI code page, the interface language's (GB18030, Big5, Shift_JIS,
EUC-KR, else Windows-1252) and then those in that order. A MobaXterm bookmark
or line that cannot be read is skipped with its line number while the others
import, port 0 is the default port, sessions are read from `[Bookmarks]`,
`[Bookmarks_n]` and any section with a `SubRep`, a file without them fails as
having no sessions, and `<default>` users take `DefaultLoginName` from the same
file.
`ParseText` keeps the same size, entry and diagnostic bounds for typed text.

## Text host list

`Text` reads one host per line of blank-separated `key=value` fields, typed or
pasted into the text area or read from a selected `.txt` file: `host` / `ip`,
`port`, `user` / `username`, `password` and `title` / `name` / `label` for the
name. Keys ignore case; `authType` is ignored, other keys are diagnosed, and a
missing password stays blank. A value opening with `"` or `'` runs to the
matching quote, where in double quotes `\"` and `\\` escape; an unquoted value is
literal up to the next blank, quotes and backslashes included, and an unclosed
quote is diagnosed. Blank lines, `#` comments and lines without a field, such
as separators, are skipped. The preview edits every field and the login of each
row, alone or for the selected rows at once, and saves only once every
selected row is valid.

## CSV host table

`CSV` reads a selected `.csv` file whose header row names the columns with the
text host list's keys, under the same rules: one host per row, each cell a
`key=value` field under its column name, a blank cell as no field, other columns
diagnosed only where a row fills them. Columns split on commas, or on semicolons
or tabs when the header has no comma; quoting follows CSV, a stray quote stays
literal, and cells other than `password` are trimmed. Rows without a value and
`#` comments are skipped; a header without a `host` or `ip` column fails as an
unsupported format. The preview is the text import's.

## SecureCRT session files

`SecureCRT` reads the `.ini` session files of SecureCRT's `Config/Sessions`
folder (`%APPDATA%\VanDyke\Config` on Windows, `~/Library/Application
Support/VanDyke/SecureCRT/Config` on macOS, `~/.vandyke/SecureCRT/Config` on
Linux), selected one by one or as the folder, whose subfolders are the groups.
A file is named after its session and holds a `T:"name"=value` line per
setting: `S:` text, `D:` a hexadecimal number, and the lines below a `B:` or
`Z:` setting, which start with a space, are its value and are skipped. A file
without such a line fails as an unsupported format.
`D:"Is Session"=00000000`, `__FolderData__.ini`, a `Default.ini` without a
host and a file with neither `Is Session`, `Hostname` nor `Protocol Name`
(the settings in `Config`) import nothing. A `Protocol Name` other than
`SSH2` is diagnosed as unsupported, and an absent one is SSH2. `Hostname`,
`Username` and the hexadecimal `[SSH2] Port` are read. Unless `Use Global
Public Key` is set, the key is `Identity Filename V2`, else `Identity
Filename`, without the options after `::` (such as `::rawkey`) or a `.pub`
suffix; a key in the Windows certificate store (`capi`) or a path with a
`${...}` variable is diagnosed instead. `Password V2` and `Password` are
encrypted: diagnosed, never decrypted. A `Firewall Name` other than `None`
(a proxy or a session used as a jump host) and a non-empty `Port Forward
Table V2` or `Reverse Forward Table V2` are diagnosed. Telnet, serial and the
other protocols, and the XML file SecureCRT's Export Settings writes, are not
read. VanDyke publishes no specification of these files: the rules follow
public session files and the client's own documentation.

## Independently verified source formats

- WindTerm: `user.sessions` JSON array, public `session.target`, `session.label`,
  `session.folder` / `session.group`, `session.port`, `session.protocol` and
  `session.uuid` fields; target userinfo and literal IPv6 are separated locally;
  hidden/private credential payloads are diagnosed, never decoded or treated as
  passwords; no claim is made to decrypt WindTerm profile data
  - [Upstream format discussion](https://github.com/kingToolbox/WindTerm/issues/533)
  - [Upstream credential-protection description](https://kingtoolbox.github.io/2021/03/11/protection-username-password/)
- Electerm: bookmarks JSON array or `{bookmarks, bookmarkGroups}`, group ancestry
  from `bookmarkGroupIds` and bookmark membership from `bookmarkIds`; readable
  password/privateKey/passphrase fields and `privateKeyPath`; `passwordEncrypted`
  is diagnosed without decoding; profile-based auth, connection scripts and
  unsupported proxy configuration are reported
  - [Bookmark schema, snapshot 3db5ec7](https://github.com/electerm/electerm/blob/3db5ec7d9a2d3833d89a7c24978e1c77526e145a/src/client/common/bookmark-schemas.js)
  - [Group tree](https://github.com/electerm/electerm/blob/3db5ec7d9a2d3833d89a7c24978e1c77526e145a/src/client/common/bookmark-group-tree.js)
  - [Password flag](https://github.com/electerm/electerm/blob/3db5ec7d9a2d3833d89a7c24978e1c77526e145a/src/client/common/pass-enc.js)
- Tabby: YAML `profiles` of type `ssh`; global `profileDefaults.ssh`, then the
  containing group's `defaults.ssh`, then profile options; group path uses
  `parentGroupId`; current upstream applies only the containing group's defaults,
  not each ancestor's options; `privateKeys` paths and `jumpHost` IDs are retained;
  vault/keychain passwords are not decrypted; agent authentication, additional
  keys, proxy commands and port forwarding require manual setup
  - [Profile merge, snapshot 467ce8e](https://github.com/Eugeny/tabby/blob/467ce8ebfa467fb88cf6d154c9a5891e3d3647f0/tabby-core/src/services/profiles.service.ts)
  - [SSH options](https://github.com/Eugeny/tabby/blob/467ce8ebfa467fb88cf6d154c9a5891e3d3647f0/tabby-ssh/src/api/interfaces.ts)
  - [Credential storage](https://github.com/Eugeny/tabby/blob/467ce8ebfa467fb88cf6d154c9a5891e3d3647f0/tabby-ssh/src/services/passwordStorage.service.ts)
- Netcatty: metadata JSON `{hosts, keys?, identities?}` and exported CSV with
  `Groups,Label,Tags,Notes,Hostname/IP,Protocol,Port,Username,Password` plus optional
  `KeyPath,Passphrase,Proxy,ProxyJump,LocalShell,SshInputCompatibility`; CSV marked
  fields use URI decoding; JSON identity/key references and host-chain IDs are
  resolved; device-encrypted credential placeholders are distinguished by their
  actual platform headers and lengths; encrypted backup envelopes are rejected;
  tags, notes, proxy configuration and group connection defaults are diagnosed
  - [CSV export, snapshot 54c4db5](https://github.com/binaricat/Netcatty/blob/54c4db5030d421f665f2d98dcaae1fb8065b8256/domain/vaultImport/csvExport.ts)
  - [CSV field markers](https://github.com/binaricat/Netcatty/blob/54c4db5030d421f665f2d98dcaae1fb8065b8256/domain/vaultImport/csvCredentialFields.ts)
  - [Host/key/identity schema](https://github.com/binaricat/Netcatty/blob/54c4db5030d421f665f2d98dcaae1fb8065b8256/domain/models/connection.ts)
  - [Credential placeholders](https://github.com/binaricat/Netcatty/blob/54c4db5030d421f665f2d98dcaae1fb8065b8256/domain/credentials.ts)
  - [Authentication selection](https://github.com/binaricat/Netcatty/blob/54c4db5030d421f665f2d98dcaae1fb8065b8256/domain/sshAuth.ts)
- ServerBox: one selected regular file, independent of its extension. The JSON
  payload has `spis` and optional `keys` as object tables (`BackupV2`) or legacy
  arrays (`BackupV1`). Object tables skip null tombstones and internal keys
  starting with `__lkpt_` or `_sbi_`, along with `_lastModTime`, `lastUpdateTs`
  and `sb_lastUpdateTs`. Ordinary IDs such as `_host` can still be imported.
  Other stores are skipped and their contents stay out of the preview.
  Import takes the first usable tag as the group and
  diagnoses local, disabled SSH and monitor-only records. It resolves the first
  key candidate by source ID, then by unique legacy name, and reads its
  `private_key` in memory. Exported identity paths are hints for manual selection.
  Unresolved keys are reported separately from unresolved jump hosts. The first
  jump candidate supplies the jump reference. Extra candidates and unsupported
  connection options are diagnosed. Saved private-key passphrases are omitted.
  An empty result with no diagnostics reports that no SSH entries were found.
  - [BackupV2 schema, snapshot a2ce2fb](https://github.com/lollipopkit/flutter_server_box/blob/a2ce2fb6d77eea15c182a071012678b3d0543fb2/lib/data/model/app/bak/backup2.dart)
  - [BackupV1 schema](https://github.com/lollipopkit/flutter_server_box/blob/a2ce2fb6d77eea15c182a071012678b3d0543fb2/lib/data/model/app/bak/backup.dart)
  - [Host fields](https://github.com/lollipopkit/flutter_server_box/blob/a2ce2fb6d77eea15c182a071012678b3d0543fb2/lib/data/model/server/server_private_info.dart)
  - [SSH credentials and jump candidates](https://github.com/lollipopkit/flutter_server_box/blob/a2ce2fb6d77eea15c182a071012678b3d0543fb2/lib/data/model/server/ssh_credential.dart)
  - [Private key JSON fields](https://github.com/lollipopkit/flutter_server_box/blob/a2ce2fb6d77eea15c182a071012678b3d0543fb2/lib/data/model/server/private_key_info.g.dart)
  - [Store metadata prefixes](https://github.com/lollipopkit/fl_lib/blob/41f01b6c8dacf7204bc8717499780bc3a8aa42b5/lib/src/core/store/iface.dart#L447-L453)

These snapshots establish format coverage, not end-to-end acceptance against every
historical release or a user's actual encrypted profile; unsupported/versioned
backup envelopes, third-party extensions and external key-file readability still
need the user's source exports and explicit credential-saving choice.

## ServerBox credential registration

Credential saving is off by default. Only the final selected rows with
credential saving enabled participate. A referenced managed key registers
a shared key credential, even when several hosts use different login names.
Reuse requires a verified private key, a compatible username, user
certificate and passphrase policy, and usable local secret material. An
encrypted key saved without a passphrase can share the same source key within
that import and prompts for its passphrase when connecting. Encrypted PuTTY
keys require their passphrase before they can be saved.

A manually selected local key and a password-only export use per-host
authentication. The selected key takes priority if the source also contains
a host password. The backup password and saved ServerBox key passphrases are
never imported. Only a passphrase entered for the selected key and verified
by opening it can be saved. Importing only host metadata keeps the existing
login method when overwriting a host.
