package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/nas"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

type nasACLRule struct {
	OwnerType  string          `json:"owner_type"`
	OwnerName  string          `json:"owner_name"`
	OwnerID    json.RawMessage `json:"owner_id,omitempty"`
	Type       string          `json:"permission_type"`
	Permission map[string]bool `json:"permission"`
	Inherit    map[string]bool `json:"inherit"`
	Level      int             `json:"level,omitempty"`
}

type nasACL struct {
	Rules     []nasACLRule `json:"acl"`
	Inherited *bool        `json:"is_inherited"`
	Writable  bool         `json:"change_permission"`
	Revision  string       `json:"revision"`
	Version   string       `json:"version"`
	Directory bool         `json:"directory"`
}

type aclJobRequest struct {
	Actor       string `json:"actor,omitempty"`
	OwnerType   string `json:"owner_type,omitempty"`
	OwnerName   string `json:"owner_name,omitempty"`
	Mode        string `json:"mode,omitempty"`
	Inherited   *bool  `json:"inherited,omitempty"`
	Recursive   bool   `json:"recursive,omitempty"`
	ACLRevision string `json:"acl_revision"`
}

func (s *Server) aclAllowed(actor config.Principal, name, root string) bool {
	cfg := s.managementSettings()
	definition, configured := s.definition(root)
	if !configured || definition.ReadOnly || cfg == nil || s.accountAdmin == nil || cfg.ACLRoots[root] == "" || !permitted(actor, root, "list") || !permitted(actor, root, "read") {
		return false
	}
	return actor.Kind == "administrator" ||
		strings.HasPrefix(actor.ID, "nas-") && s.settingsUser(name) ||
		actor.Kind == "application" && slices.Contains(s.applicationAccountOperations(cfg, actor), "permissions")
}

func aclRuleSignature(rules []nasACLRule) string {
	values := make([]string, 0, len(rules))
	for _, rule := range rules {
		rule.OwnerID, rule.Level = nil, 0
		permission := map[string]bool{}
		inherit := map[string]bool{}
		for key, enabled := range rule.Permission {
			if enabled {
				permission[key] = true
			}
		}
		for key, enabled := range rule.Inherit {
			if enabled {
				inherit[key] = true
			}
		}
		rule.Permission, rule.Inherit = permission, inherit
		raw, _ := json.Marshal(rule)
		values = append(values, string(raw))
	}
	slices.Sort(values)
	raw, _ := json.Marshal(values)
	return string(raw)
}

func readNASACL(ctx context.Context, session *nas.AdminSession, absolute string, info files.Info) (nasACL, error) {
	var acl nasACL
	if err := session.Call(ctx, "SYNO.Core.ACL", "get",
		map[string]any{"file_path": absolute, "type": "all", "include_noname_rules": true}, &acl); err != nil {
		return acl, err
	}
	if acl.Inherited == nil || acl.Rules == nil || len(acl.Rules) > 512 {
		return acl, nas.ErrUnavailable
	}
	for _, rule := range acl.Rules {
		if rule.OwnerType == "" || rule.Type != "allow" && rule.Type != "deny" || rule.Permission == nil || rule.Inherit == nil || rule.Level < 0 {
			return acl, nas.ErrUnavailable
		}
	}
	acl.Version, acl.Directory = info.Version, info.Directory
	currentRules, err := json.Marshal(acl.Rules)
	if err != nil {
		return acl, nas.ErrUnavailable
	}
	acl.Revision = config.KeyHash(absolute + "\x00" + info.Identity + "\x00" + string(currentRules) + "\x00" + map[bool]string{true: "inherited", false: "explicit"}[*acl.Inherited])
	return acl, nil
}

func (s *Server) getNASFileACL(w http.ResponseWriter, r *http.Request) {
	auth, cfg, ok := s.accountAccess(w, r, "permissions")
	if !ok {
		return
	}
	id := r.URL.Query().Get("root")
	name, ok := requestPath(w, r, false)
	if !ok {
		return
	}
	if !s.aclAllowed(auth.principal, auth.name, id) || !sharePathAllowed(name) || strings.Contains(name, "_SYNOFM_") {
		fail(w, r, "permission_denied")
		return
	}
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	root, release, err := s.openRoot(ctx, auth.principal, id)
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	defer release()
	info, err := root.Stat(name)
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	session, err := s.accountAdmin.Login(ctx)
	if err != nil {
		accountFailure(w, r, err)
		return
	}
	defer session.Close()
	acl, err := readNASACL(ctx, session, path.Join(cfg.ACLRoots[id], name), info)
	if err != nil {
		accountFailure(w, r, err)
		return
	}
	send(w, http.StatusOK, acl)
}

func (s *Server) validACLChange(cfg *config.AccountManagement, change *aclJobRequest) bool {
	if change == nil || !validVideoToken(change.ACLRevision, 64) {
		return false
	}
	if change.Mode == "" {
		return change.Inherited != nil && change.OwnerName == "" && change.OwnerType == ""
	}
	if !slices.Contains([]string{"read", "modify", "deny", "remove"}, change.Mode) {
		return false
	}
	switch change.OwnerType {
	case "group":
		if cfg.UsesDSMGroups() {
			return cfg.AllowsGroupName(change.OwnerName)
		}
		return slices.Contains(cfg.Groups, change.OwnerName)
	case "user":
		_, err := s.accountIdentity(cfg, change.OwnerName)
		return err == nil
	default:
		return false
	}
}

func (s *Server) submitNASFileACL(w http.ResponseWriter, r *http.Request) {
	auth, cfg, ok := s.accountAccess(w, r, "permissions")
	if !ok {
		return
	}
	var input jobRequest
	if !decode(w, r, &input) {
		return
	}
	if !s.aclAllowed(auth.principal, auth.name, input.RootID) {
		fail(w, r, "permission_denied")
		return
	}
	name, err := files.Path(input.Source, false)
	key := r.Header.Get("Idempotency-Key")
	if err != nil || !sharePathAllowed(name) || strings.Contains(name, "_SYNOFM_") || !validVideoToken(input.SourceVersion, 64) ||
		input.TargetParent != "" || input.TargetName != "" || len(key) < 8 || len(key) > 128 || containsControl(key) ||
		!s.validACLChange(cfg, input.ACL) {
		fail(w, r, "invalid_request")
		return
	}
	if cfg.UsesDSMGroups() && input.ACL.OwnerType == "group" {
		session, loginErr := s.accountAdmin.Login(r.Context())
		if loginErr != nil {
			accountFailure(w, r, loginErr)
			return
		}
		managedGroups, groupErr := s.resolveManagedGroups(r.Context(), session, cfg)
		session.Close()
		if groupErr != nil {
			accountFailure(w, r, groupErr)
			return
		}
		if !slices.Contains(managedGroups, input.ACL.OwnerName) {
			fail(w, r, "invalid_request")
			return
		}
	}
	audit, ok := s.auditPermission(w, r, auth, "directory_acl", input.RootID, input.ACL.OwnerType+" "+input.ACL.OwnerName+" "+input.ACL.Mode)
	if !ok {
		return
	}
	input.Source, input.ACL.Actor = name, auth.name
	root, release, err := s.openRoot(r.Context(), auth.principal, input.RootID)
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	defer release()
	body, _ := json.Marshal(input)
	job, created, err := s.store.Submit(r.Context(), store.Job{Owner: auth.principal.ID, Kind: "acl", Request: body, RootRevision: root.Revision},
		key, config.KeyHash("acl\x00"+root.Revision+"\x00"+string(body)), s.config.MaxQueuedJobs)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrConflict):
			fail(w, r, "idempotency_conflict")
		case errors.Is(err, store.ErrQueueFull):
			fail(w, r, "queue_full")
		default:
			fail(w, r, "storage_failure")
		}
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusAccepted
		s.wakeJobs()
	}
	audit.Job = job.ID
	audit.Outcome = "submitted"
	send(w, status, job)
}

func editNASACL(acl nasACL, change aclJobRequest, directory bool) ([]nasACLRule, bool) {
	explicit := make([]nasACLRule, 0, len(acl.Rules)+1)
	for _, entry := range acl.Rules {
		if entry.Level == 0 && (change.Mode == "" || entry.OwnerType != change.OwnerType || !strings.EqualFold(entry.OwnerName, change.OwnerName)) {
			explicit = append(explicit, entry)
		}
	}
	if change.Mode != "" && change.Mode != "remove" {
		rule := nasACLRule{OwnerType: change.OwnerType, OwnerName: change.OwnerName, Type: "allow",
			Permission: map[string]bool{"read_data": true, "exe_file": true, "read_attr": true, "read_ext_attr": true, "read_perm": true},
			Inherit:    map[string]bool{"this_folder": true, "all_descendants": directory, "child_files": false, "child_folders": false}}
		if change.Mode != "read" {
			for _, right := range []string{"write_data", "append_data", "delete", "delete_sub", "write_attr", "write_ext_attr"} {
				rule.Permission[right] = true
			}
		}
		if change.Mode == "deny" {
			rule.Type = "deny"
		}
		explicit = append(explicit, rule)
	}
	inherited := *acl.Inherited
	if change.Inherited != nil {
		inherited = *change.Inherited
	}
	return explicit, inherited
}

var errACLTargetLimit = errors.New("acl_target_limit")

type aclTarget struct {
	name string
	info files.Info
}

func (x *execution) applyNASACL() error {
	cfg := x.server.managementSettings()
	change := x.request.ACL
	if change == nil || cfg == nil || !x.server.validACLChange(cfg, change) {
		return os.ErrPermission
	}
	initial, err := x.root.Stat(x.request.Source)
	if err != nil {
		return err
	}
	if initial.Version != x.request.SourceVersion || change.Recursive && !initial.Directory {
		return files.ErrChanged
	}
	targets := []aclTarget{{x.request.Source, initial}}
	if change.Recursive {
		const limit = 1000
		for index := 0; index < len(targets); index++ {
			if err := x.check(); err != nil {
				return err
			}
			target := targets[index]
			if !target.info.Directory {
				continue
			}
			items, more, err := x.root.List(x.ctx, target.name, "", limit)
			if err != nil {
				return err
			}
			if more || len(targets)+len(items) > limit {
				return errACLTargetLimit
			}
			for _, child := range items {
				name := path.Join(target.name, child.Name)
				if sharePathAllowed(name) && !strings.HasSuffix(name, ".uploading") && !strings.Contains(name, "_SYNOFM_") {
					targets = append(targets, aclTarget{name, child})
				}
			}
		}
	}
	session, err := x.server.accountAdmin.Login(x.ctx)
	if err != nil {
		return err
	}
	defer session.Close()
	if change.OwnerType == "user" {
		if err := x.server.ensureNotDSMAdministrator(x.ctx, session, change.OwnerName); err != nil {
			return os.ErrPermission
		}
	}
	if change.OwnerType == "group" && cfg.UsesDSMGroups() {
		managedGroups, err := x.server.resolveManagedGroups(x.ctx, session, cfg)
		if err != nil {
			return err
		}
		if !slices.Contains(managedGroups, change.OwnerName) {
			return os.ErrPermission
		}
	}
	base := cfg.ACLRoots[x.request.RootID]
	startACL, err := readNASACL(x.ctx, session, path.Join(base, x.request.Source), initial)
	if err != nil {
		return err
	}
	if startACL.Revision != change.ACLRevision {
		return files.ErrChanged
	}
	// Apply children before their parent so a parent change cannot cut off traversal.
	for index := len(targets) - 1; index >= 0; index-- {
		if err := x.check(); err != nil {
			return err
		}
		target := targets[index]
		still, err := x.root.Stat(target.name)
		if err != nil || still.Identity != target.info.Identity {
			return files.ErrChanged
		}
		absolute := path.Join(base, target.name)
		acl, err := readNASACL(x.ctx, session, absolute, still)
		if err != nil {
			return err
		}
		if !acl.Writable {
			return os.ErrPermission
		}
		if index == 0 && acl.Revision != change.ACLRevision {
			return files.ErrChanged
		}
		rules, inherited := editNASACL(acl, *change, still.Directory)
		explicit := make([]nasACLRule, 0, len(acl.Rules))
		for _, rule := range acl.Rules {
			if rule.Level == 0 {
				explicit = append(explicit, rule)
			}
		}
		if inherited != *acl.Inherited || aclRuleSignature(rules) != aclRuleSignature(explicit) {
			x.result.Phase, x.result.TargetPath = "acl_change_pending", target.name
			if err := x.save(true); err != nil {
				return err
			}
			latest, err := x.root.Stat(target.name)
			if err != nil || latest.Identity != still.Identity {
				return files.ErrChanged
			}
			fields := map[string]any{"file_path": absolute, "files": absolute, "dirPaths": "/" + x.root.Config.SMB.Share,
				"change_acl": true, "rules": rules, "inherited": inherited, "acl_recur": false}
			if err := session.Call(x.ctx, "SYNO.Core.ACL", "set", fields, nil); err != nil {
				return files.ErrOutcomeUncertain
			}
			after, err := x.root.Stat(target.name)
			if err != nil || after.Identity != target.info.Identity {
				return files.ErrOutcomeUncertain
			}
			got, err := readNASACL(x.ctx, session, absolute, after)
			if err != nil {
				return files.ErrOutcomeUncertain
			}
			var confirmed []nasACLRule
			for _, rule := range got.Rules {
				if rule.Level == 0 {
					confirmed = append(confirmed, rule)
				}
			}
			if inherited != *got.Inherited || aclRuleSignature(rules) != aclRuleSignature(confirmed) {
				return files.ErrOutcomeUncertain
			}
		}
		x.job.ConfirmedItems++
		x.result.Phase = "acl_verified"
		if err := x.save(true); err != nil {
			return err
		}
	}
	return nil
}
