package migration

import (
	"bytes"
	"encoding/json"
	"encoding/json/jsontext"
	"io"
	"slices"
	"strings"
	"unicode"
)

// Allow room for metadata and tombstones alongside up to MaxEntries records.
const serverBoxTableMemberLimit = MaxEntries + 32

type serverBoxJSON struct {
	*jsontext.Decoder
	data []byte
}

func newServerBoxJSON(data []byte) serverBoxJSON {
	// jsontext parses directly from a bytes.Buffer and rejects duplicate names.
	return serverBoxJSON{jsontext.NewDecoder(bytes.NewBuffer(data)), data}
}

type serverBoxField struct {
	kind jsontext.Kind
	text string
	raw  jsontext.Value
}

type serverBoxFields map[string]serverBoxField

type serverBoxKey struct {
	id, name string
	raw      jsontext.Value
	material []byte
}

type serverBoxKeys struct {
	ids   map[string]*serverBoxKey
	names map[string]*serverBoxKey
}

func (keys serverBoxKeys) lookup(ref string) *serverBoxKey {
	if key := keys.ids[ref]; key != nil {
		return key
	}
	return keys.names[ref]
}

type serverBoxHost struct {
	id  string
	row serverBoxFields
}

func parseServerBox(data []byte, password string) (Result, error) {
	plain, err := unpackServerBox(data, password)
	if err != nil {
		return Result{}, err
	}
	return newServerBoxJSON(plain).backup()
}

func (j serverBoxJSON) backup() (Result, error) {
	keys := serverBoxKeys{make(map[string]*serverBoxKey), make(map[string]*serverBoxKey)}
	var hosts []serverBoxHost
	var hasHosts bool
	err := j.object(func(field string) error {
		switch field {
		case "spis":
			hasHosts = true
			var err error
			hosts, err = j.hosts()
			return err
		case "keys":
			return j.table(keys.add)
		default:
			return serverBoxFormat(j.SkipValue())
		}
	})
	if err != nil {
		return Result{}, err
	}
	if _, err := j.ReadToken(); err != io.EOF || !hasHosts {
		return Result{}, ErrFormat
	}
	return buildServerBoxResult(hosts, keys)
}

func serverBoxFormat(err error) error {
	if err != nil {
		return ErrFormat
	}
	return nil
}

func (j serverBoxJSON) expect(kind jsontext.Kind) error {
	tok, err := j.ReadToken()
	if err != nil || tok.Kind() != kind {
		return ErrFormat
	}
	return nil
}

func (j serverBoxJSON) object(visit func(string) error) error {
	if err := j.expect('{'); err != nil {
		return err
	}
	for j.PeekKind() != '}' {
		field, err := j.ReadToken()
		if err != nil || field.Kind() != '"' {
			return ErrFormat
		}
		if err := visit(field.String()); err != nil {
			return err
		}
	}
	return j.expect('}')
}

func (j serverBoxJSON) table(read func(string, serverBoxJSON) error) error {
	count := 0
	readRow := func(id string) error {
		if count == MaxEntries {
			return ErrTooLarge
		}
		count++
		return read(id, j)
	}
	switch j.PeekKind() {
	case '{':
		members := 0
		return j.object(func(id string) error {
			if members == serverBoxTableMemberLimit {
				return ErrTooLarge
			}
			members++
			if serverBoxMetaKey(id) || j.PeekKind() == 'n' {
				return serverBoxFormat(j.SkipValue())
			}
			if id == "" {
				return ErrFormat
			}
			return readRow(id)
		})
	case '[':
		if err := j.expect('['); err != nil {
			return err
		}
		for j.PeekKind() != ']' {
			if err := readRow(""); err != nil {
				return err
			}
		}
		return j.expect(']')
	}
	return ErrFormat
}

func serverBoxMetaKey(id string) bool {
	return strings.HasPrefix(id, "__lkpt_") || strings.HasPrefix(id, "_sbi_") ||
		id == "_lastModTime" || id == "lastUpdateTs" || id == "sb_lastUpdateTs"
}

// Capture only fields this importer recognizes. Values are spans in the
// original input so ignored stores and unused keys need no decoded copies.
func (j serverBoxJSON) fields(selection ...map[string]jsontext.Kind) (serverBoxFields, error) {
	fields := make(serverBoxFields)
	err := j.object(func(field string) error {
		for _, selected := range selection {
			if kind, ok := selected[field]; ok {
				text := (kind == '"' || kind == '0') && field != "pwd" && field != "private_key"
				parsed, err := j.field(text)
				fields[field] = parsed
				return err
			}
		}
		return serverBoxFormat(j.SkipValue())
	})
	return fields, err
}

func (j serverBoxJSON) field(text bool) (serverBoxField, error) {
	if text && j.PeekKind() == '"' {
		token, err := j.ReadToken()
		if err != nil {
			return serverBoxField{}, ErrFormat
		}
		return serverBoxField{kind: '"', text: token.String()}, nil
	}
	value, err := j.ReadValue()
	if err != nil {
		return serverBoxField{}, ErrFormat
	}
	end := int(j.InputOffset())
	return serverBoxField{kind: value.Kind(), raw: j.data[end-len(value) : end]}, nil
}

func (f serverBoxFields) valid(schema map[string]jsontext.Kind) bool {
	for field, expected := range schema {
		actual := f[field].kind
		if expected == 0 || actual == 0 || actual == 'n' || actual == expected ||
			expected == 't' && actual == 'f' || expected == '0' && actual == '"' {
			continue
		}
		return false
	}
	return true
}

func (f serverBoxFields) id(outer string) (string, error) {
	id := f["id"].text
	if outer == "" {
		return id, nil
	}
	if id != "" && id != outer {
		return "", ErrFormat
	}
	return outer, nil
}

var serverBoxKeyFields = map[string]jsontext.Kind{"id": '"', "name": '"', "private_key": '"'}

func (keys serverBoxKeys) add(outer string, j serverBoxJSON) error {
	row, err := j.fields(serverBoxKeyFields)
	if err != nil || !row.valid(serverBoxKeyFields) {
		return ErrFormat
	}
	id, err := row.id(outer)
	if err != nil || id == "" || keys.ids[id] != nil {
		return ErrFormat
	}
	name := row["name"].text
	if name == "" {
		name = id
	}
	key := &serverBoxKey{id: id, name: name, raw: row["private_key"].raw}
	keys.ids[id] = key
	if _, exists := keys.names[name]; exists {
		keys.names[name] = nil // Only an unambiguous legacy display name can resolve.
	} else {
		keys.names[name] = key
	}
	return nil
}

var serverBoxHostFields = map[string]jsontext.Kind{
	"id": '"', "name": '"', "ssh": '{', "sshEnabled": 't', "local": 't', "tags": '[',
	"monitorHttp": 0, "wolCfg": 0, "envs": 0, "bmc": 0, "custom": 0,
}

var serverBoxSSHFields = map[string]jsontext.Kind{
	"ip": '"', "port": '0', "user": '"', "pwd": '"',
	"keyIds": '[', "pubKeyId": '"', "keyId": '"', "identityFiles": '[', "keyPath": '"',
	"jumpIds": '[', "jumpId": '"', "alterUrl": '"', "proxyCommand": '"', "identityAgent": '"',
	"forwardAgent": 't', "controlPath": '"', "fileTransport": '"', "allowLegacyAlgorithms": 't',
}

func (j serverBoxJSON) hosts() ([]serverBoxHost, error) {
	objectTable := j.PeekKind() == '{'
	var hosts []serverBoxHost
	ids := make(map[string]bool)
	err := j.table(func(outer string, j serverBoxJSON) error {
		row, err := j.fields(serverBoxHostFields, serverBoxSSHFields)
		if err != nil || !row.valid(serverBoxHostFields) {
			return ErrFormat
		}
		id, err := row.id(outer)
		if err != nil || id != "" && ids[id] {
			return ErrFormat
		}
		ids[id] = true
		hosts = append(hosts, serverBoxHost{id: id, row: row})
		return nil
	})
	if objectTable {
		slices.SortFunc(hosts, func(a, b serverBoxHost) int { return strings.Compare(a.id, b.id) })
	}
	return hosts, err
}

func (f serverBoxFields) ssh() (serverBoxFields, error) {
	if f["local"].kind == 't' || f["sshEnabled"].kind == 'f' || f["ssh"].kind == 'n' {
		return nil, nil
	}
	if raw := f["ssh"].raw; raw != nil {
		return newServerBoxJSON(raw).fields(serverBoxSSHFields)
	}
	if f["ip"].text != "" {
		return f, nil
	}
	if kind := f["ip"].kind; kind != 0 && kind != 'n' && kind != '"' {
		return nil, ErrFormat
	}
	return nil, nil
}

type serverBoxChoice struct {
	first string
	extra bool
}

func (choice serverBoxChoice) withLegacy(old string) serverBoxChoice {
	if strings.TrimSpace(old) != "" {
		if choice.first == "" {
			choice.first = old
		} else if old != choice.first {
			choice.extra = true
		}
	}
	return choice
}

func (f serverBoxFields) candidates(field string) (serverBoxChoice, error) {
	var choice serverBoxChoice
	raw := f[field].raw
	if raw.Kind() != '[' {
		return choice, nil
	}
	j := newServerBoxJSON(raw)
	if err := j.expect('['); err != nil {
		return choice, err
	}
	for count := 0; j.PeekKind() != ']'; count++ {
		if count == MaxEntries {
			return choice, ErrTooLarge
		}
		tok, err := j.ReadToken()
		if err != nil || tok.Kind() != '"' {
			return choice, ErrFormat
		}
		value := tok.String()
		if field == "tags" {
			value = strings.TrimSpace(value)
			if strings.ContainsFunc(value, unicode.IsControl) {
				continue
			}
		}
		if strings.TrimSpace(value) == "" {
			continue
		}
		if choice.first == "" {
			choice.first = value
		} else if field == "tags" || value != choice.first {
			choice.extra = true
		}
	}
	return choice, j.expect(']')
}

type serverBoxResult struct {
	Result
	issueCount  int
	secretBytes int64
}

func buildServerBoxResult(hosts []serverBoxHost, keys serverBoxKeys) (Result, error) {
	var result serverBoxResult
	for _, host := range hosts {
		if err := result.addHost(host, keys); err != nil {
			for _, entry := range result.Entries {
				clear(entry.Password)
			}
			for _, key := range keys.ids {
				clear(key.material)
			}
			return Result{}, err
		}
	}
	return result.Result, nil
}

func (r *serverBoxResult) addIssue(issues *[]Issue, name, code, field string) error {
	if r.issueCount == MaxIssues {
		return ErrTooLarge
	}
	r.issueCount++
	if strings.ContainsFunc(name, unicode.IsControl) {
		name = ""
	}
	*issues = append(*issues, Issue{Code: code, Name: name, Field: field})
	return nil
}

func (r *serverBoxResult) secret(raw jsontext.Value) ([]byte, error) {
	if raw.Kind() != '"' {
		return nil, nil
	}
	secret, err := jsontext.AppendUnquote(nil, raw)
	if err != nil || r.secretBytes+int64(len(secret)) > MaxBytes {
		clear(secret)
		if err != nil {
			return nil, ErrFormat
		}
		return nil, ErrTooLarge
	}
	r.secretBytes += int64(len(secret))
	return secret, nil
}

func (r *serverBoxResult) addHost(host serverBoxHost, keys serverBoxKeys) error {
	row := host.row
	e := Entry{ID: host.id, Name: row["name"].text}
	ssh, err := row.ssh()
	if err != nil || ssh != nil && !ssh.valid(serverBoxSSHFields) {
		return ErrFormat
	}
	if ssh == nil {
		return r.addIssue(&r.Issues, e.Name, "unsupported-protocol", "type")
	}
	e.Address, e.User = ssh["ip"].text, ssh["user"].text
	if ssh["user"].kind != '"' {
		e.User = "root"
	}
	switch field := ssh["port"]; field.kind {
	case '0':
		e.Port = port(json.Number(field.raw))
	case '"':
		e.Port = port(field.text)
		if e.Port == 0 {
			e.Port = -1
		}
	}
	if e.Name == "" {
		e.Name = e.Address
	}
	if err := r.mapServerBoxRoute(&e, row, ssh); err != nil {
		return err
	}
	if err := r.mapServerBoxAuth(&e, ssh, keys); err != nil {
		return err
	}
	r.Entries = append(r.Entries, e)
	return nil
}

func (r *serverBoxResult) mapServerBoxRoute(e *Entry, row, ssh serverBoxFields) error {
	tags, err := row.candidates("tags")
	if err != nil {
		return err
	}
	e.Group = tags.first
	jumps, err := ssh.candidates("jumpIds")
	if err != nil {
		return err
	}
	jumps = jumps.withLegacy(ssh["jumpId"].text)
	if jumps.first != "" {
		e.Jumps = []Hop{{Ref: jumps.first}}
	}
	if err := r.unsupported(e, serverBoxWarning{"tags", tags.extra}, serverBoxWarning{"jumpIds", jumps.extra}); err != nil {
		return err
	}
	for _, field := range []string{"monitorHttp", "wolCfg", "envs", "bmc", "custom"} {
		if err := r.unsupported(e, serverBoxWarning{field, row[field].active()}); err != nil {
			return err
		}
	}
	return nil
}

func (f serverBoxField) active() bool {
	switch f.kind {
	case 0, 'n', 'f':
		return false
	case '"':
		return f.text != "" || len(f.raw) > 2
	case '{', '[':
		return len(bytes.TrimSpace(f.raw[1:len(f.raw)-1])) != 0
	}
	return true
}

type serverBoxWarning struct {
	field  string
	active bool
}

func (r *serverBoxResult) unsupported(e *Entry, warnings ...serverBoxWarning) error {
	for _, warning := range warnings {
		if warning.active {
			if err := r.addIssue(&e.Issues, e.Name, "unsupported-field", warning.field); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r *serverBoxResult) mapServerBoxAuth(e *Entry, ssh serverBoxFields, keys serverBoxKeys) error {
	ids, err := ssh.candidates("keyIds")
	if err != nil {
		return err
	}
	paths, err := ssh.candidates("identityFiles")
	if err != nil {
		return err
	}
	paths = paths.withLegacy(ssh["keyPath"].text)
	legacy := []string{ssh["pubKeyId"].text, ssh["keyId"].text}
	ref := ids.withLegacy(legacy[0]).withLegacy(legacy[1]).first
	if err := r.unsupported(e,
		serverBoxWarning{"keyIds", ids.extra},
		serverBoxWarning{"identityFiles", paths.extra || ref != "" && paths.first != ""},
		serverBoxWarning{"pwd", ssh["pwd"].active() && (ref != "" || paths.first != "")},
	); err != nil {
		return err
	}
	if err := r.serverBoxSSHOptions(e, ssh); err != nil {
		return err
	}
	if ref != "" {
		return r.mapServerBoxKey(e, keys, ref, legacy)
	}
	if paths.first != "" {
		e.KeyPathHint = paths.first
		return nil
	}
	e.Password, err = r.secret(ssh["pwd"].raw)
	return err
}

func (r *serverBoxResult) mapServerBoxKey(e *Entry, keys serverBoxKeys, ref string, legacy []string) error {
	key := keys.lookup(ref)
	if key == nil || key.raw.Kind() != '"' || len(key.raw) == 2 {
		return r.addIssue(&e.Issues, e.Name, "missing-credential", "keyIds")
	}
	for _, id := range legacy {
		if strings.TrimSpace(id) != "" && keys.lookup(id) != key {
			return r.addIssue(&e.Issues, e.Name, "missing-credential", "keyIds")
		}
	}
	if key.material == nil {
		var err error
		key.material, err = r.secret(key.raw)
		if err != nil {
			return err
		}
	}
	e.ManagedKeyID, e.KeyName, e.PrivateKey = key.id, key.name, key.material
	return nil
}

func (r *serverBoxResult) serverBoxSSHOptions(e *Entry, ssh serverBoxFields) error {
	for _, field := range []string{"alterUrl", "proxyCommand", "identityAgent", "controlPath"} {
		if err := r.unsupported(e, serverBoxWarning{field, ssh[field].active()}); err != nil {
			return err
		}
	}
	transport := ssh["fileTransport"].text
	return r.unsupported(e,
		serverBoxWarning{"fileTransport", transport != "" && transport != "sftp"},
		serverBoxWarning{"forwardAgent", ssh["forwardAgent"].active()},
		serverBoxWarning{"allowLegacyAlgorithms", ssh["allowLegacyAlgorithms"].active()},
	)
}
