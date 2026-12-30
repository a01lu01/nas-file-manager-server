package nas

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	smb "github.com/cloudsoda/go-smb2"
)

type Session struct {
	Principal config.Principal
	Name      string
	UID       uint32
	ClientID  string
	Expires   time.Time
	actor     *actor
}

type actor struct {
	groups      []string
	principal   config.Principal
	name        string
	password    string
	expires     time.Time
	idle        []*connection
	connections int
}

type connection struct {
	net.Conn
	session  *smb.Session
	shares   map[string]*smb.Share
	lastUsed time.Time
	broken   atomic.Bool
}

type Manager struct {
	config     config.NAS
	mu         sync.Mutex
	sessions   map[[32]byte]Session
	actors     map[string]*actor
	wake       chan struct{}
	slots      chan struct{}
	loginSlots chan struct{}
	closed     bool
	ctx        context.Context
	cancel     context.CancelFunc
	workers    sync.WaitGroup
}

func New(c config.NAS) *Manager {
	ctx, cancel := context.WithCancel(context.Background())
	m := &Manager{config: c, sessions: map[[32]byte]Session{}, actors: map[string]*actor{}, wake: make(chan struct{}),
		slots: make(chan struct{}, c.MaxConnections), loginSlots: make(chan struct{}, 2), ctx: ctx, cancel: cancel}
	m.workers.Go(m.sweep)
	return m
}

func tokenHash(token string) [32]byte { return sha256.Sum256([]byte(token)) }

func (m *Manager) Login(ctx context.Context, name, password string) (string, Session, error) {
	return m.LoginClient(ctx, name, password, "")
}

func (m *Manager) LoginClient(ctx context.Context, name, password, clientID string) (string, Session, error) {
	if clientID != "" && (len(clientID) < 8 || !config.ValidID(clientID)) {
		return "", Session{}, ErrUnauthorized
	}
	if password == "" || len(password) > 1024 {
		return "", Session{}, ErrUnauthorized
	}
	select {
	case m.loginSlots <- struct{}{}:
		defer func() { <-m.loginSlots }()
	case <-ctx.Done():
		return "", Session{}, ctx.Err()
	}
	identity, err := ReadAccount(m.config, name)
	if err != nil {
		return "", Session{}, err
	}
	principal := Principal(identity, m.config.Rules)
	if len(principal.Grants) == 0 {
		return "", Session{}, ErrUnauthorized
	}
	if err := m.reserve(ctx); err != nil {
		return "", Session{}, err
	}
	conn, err := m.dial(ctx, identity.Name, password)
	if err != nil {
		<-m.slots
		return "", Session{}, err
	}
	var secret [32]byte
	if _, err = rand.Read(secret[:]); err != nil {
		conn.Close()
		<-m.slots
		return "", Session{}, ErrUnavailable
	}
	token := base64.RawURLEncoding.EncodeToString(secret[:])
	expires := time.Now().Add(time.Duration(m.config.SessionMinutes) * time.Minute)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cleanLocked()
	if m.closed || len(m.sessions) >= m.config.MaxSessions {
		conn.Close()
		<-m.slots
		return "", Session{}, ErrCapacity
	}
	a := m.actors[principal.ID]
	if a == nil {
		a = &actor{principal: principal, name: identity.Name}
		m.actors[principal.ID] = a
	}
	a.password, a.expires = password, expires
	a.principal = principal
	a.groups = identity.Groups
	if a.connections < 2 {
		a.idle = append(a.idle, conn)
		a.connections++
	} else {
		conn.Close()
		<-m.slots
	}
	uid, _ := strconv.ParseUint(identity.UID, 10, 32)
	session := Session{Principal: principal, Name: identity.Name, UID: uint32(uid), ClientID: clientID, Expires: expires, actor: a}
	m.sessions[tokenHash(token)] = session
	m.notifyLocked()
	return token, session, nil
}

// VerifyViewer verifies NAS credentials for a public share without creating an
// application session or retaining the password in the file connection pool.
func (m *Manager) VerifyViewer(ctx context.Context, name, password string) (string, string, error) {
	if password == "" || len(password) > 1024 {
		return "", "", ErrUnauthorized
	}
	select {
	case m.loginSlots <- struct{}{}:
		defer func() { <-m.loginSlots }()
	case <-ctx.Done():
		return "", "", ctx.Err()
	}
	identity, err := ReadAccount(m.config, name)
	if err != nil {
		return "", "", err
	}
	principal := Principal(identity, m.config.Rules)
	if len(principal.Grants) == 0 {
		return "", "", ErrUnauthorized
	}
	if err := m.reserve(ctx); err != nil {
		return "", "", err
	}
	defer func() { <-m.slots }()
	conn, err := m.dial(ctx, identity.Name, password)
	if err != nil {
		return "", "", err
	}
	conn.Close()
	return identity.Name, principal.ID, nil
}

func (m *Manager) dial(ctx context.Context, name, password string) (*connection, error) {
	conn, err := (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, "tcp", m.config.Server)
	if err != nil {
		return nil, ErrUnavailable
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	deadline := time.Now().Add(25 * time.Second)
	if value, ok := ctx.Deadline(); ok && value.Before(deadline) {
		deadline = value
	}
	conn.SetDeadline(deadline)
	dialer := smb.Dialer{Initiator: &smb.NTLMInitiator{User: name, Password: password}, Negotiator: smb.Negotiator{RequireMessageSigning: true}}
	session, err := dialer.DialConn(ctx, conn, m.config.Server)
	stopped := stop()
	if err != nil || !stopped || ctx.Err() != nil {
		conn.Close()
		var response *smb.ResponseError
		if errors.As(err, &response) {
			return nil, ErrUnauthorized
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, ErrUnavailable
	}
	conn.SetDeadline(time.Time{})
	return &connection{Conn: conn, session: session, shares: map[string]*smb.Share{}, lastUsed: time.Now()}, nil
}

func (m *Manager) Lookup(token string) (Session, bool) {
	if len(token) != 43 {
		return Session{}, false
	}
	m.mu.Lock()
	value, ok := m.sessions[tokenHash(token)]
	if value.actor != nil {
		value.Principal = value.actor.principal
	}
	valid := ok && !m.closed && time.Now().Before(value.Expires)
	m.mu.Unlock()
	if valid && !m.current(value.Principal) {
		return Session{}, false
	}
	return value, valid
}
func (m *Manager) current(principal config.Principal) bool {
	if m.config.Platform != "ugos" {
		return true
	}
	current, ok := ResolveAccountOwner(m.config, principal.ID)
	if !ok || !reflect.DeepEqual(current.Grants, principal.Grants) {
		m.RevokeIdentity(principal.ID)
		return false
	}
	return true
}

func (m *Manager) Logout(token string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.sessions, tokenHash(token))
	// Accepted durable jobs can use the user's currently authenticated credential
	// until it expires. Logout revokes this browser token immediately.
	m.notifyLocked()
}

func (m *Manager) revokeActors(match func(string, *actor) bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, account := range m.actors {
		if match(id, account) {
			account.password = ""
			account.expires = time.Time{}
			for key, session := range m.sessions {
				if session.actor == account {
					delete(m.sessions, key)
				}
			}
		}
	}
	m.cleanLocked()
	m.notifyLocked()
}

func (m *Manager) RevokeIdentity(id string) {
	m.revokeActors(func(current string, _ *actor) bool { return id == current })
}

func (m *Manager) RevokeManagedPermission(kind, name string) {
	m.revokeActors(func(_ string, account *actor) bool {
		if kind == "user" {
			return strings.EqualFold(name, account.name)
		}
		for _, group := range account.groups {
			if strings.EqualFold(name, group) {
				return true
			}
		}
		return false
	})
}

func (m *Manager) Principal(id string) (config.Principal, bool) {
	m.mu.Lock()
	a := m.actors[id]
	if a == nil || m.closed || !time.Now().Before(a.expires) {
		m.mu.Unlock()
		return config.Principal{}, false
	}
	p := a.principal
	m.mu.Unlock()
	if !m.current(p) {
		return config.Principal{}, false
	}
	return p, true
}

func (m *Manager) Owners() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var owners []string
	for id, a := range m.actors {
		if time.Now().Before(a.expires) {
			owners = append(owners, id)
		}
	}
	return owners
}

func (m *Manager) OpenRoot(ctx context.Context, owner string, root config.Root) (*files.Root, func(), error) {
	if m.config.Platform == "ugos" {
		if _, ok := m.Principal(owner); !ok {
			return nil, nil, ErrUnauthorized
		}
	}
	waitCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	conn, a, err := m.acquire(waitCtx, owner)
	if err != nil {
		return nil, nil, err
	}
	stopOpening := context.AfterFunc(waitCtx, func() { conn.broken.Store(true); conn.Close() })
	finishOpening := func() {
		if !stopOpening() || waitCtx.Err() != nil {
			conn.broken.Store(true)
		}
	}
	stop := context.AfterFunc(ctx, func() { conn.broken.Store(true); conn.Close() })
	var once sync.Once
	release := func() {
		once.Do(func() {
			if !stop() || ctx.Err() != nil {
				conn.broken.Store(true)
			}
			m.release(a, conn)
		})
	}
	deadline := time.Now().Add(25 * time.Second)
	if value, ok := waitCtx.Deadline(); ok && value.Before(deadline) {
		deadline = value
	}
	conn.SetDeadline(deadline)
	share := conn.shares[root.SMB.Share]
	if share == nil {
		share, err = conn.session.WithContext(waitCtx).Mount(root.SMB.Share)
		if err == nil {
			conn.shares[root.SMB.Share] = share
		}
	}
	conn.SetDeadline(time.Time{})
	if err != nil {
		finishOpening()
		conn.broken.Store(true)
		release()
		return nil, nil, err
	}
	opened, err := files.OpenSMB(root, files.SMBTransport{Share: share.WithContext(ctx), Connection: conn, Context: ctx,
		OpenContext: waitCtx, Namespace: m.config.Server + "/" + root.SMB.Share, Poison: func() { conn.broken.Store(true) }})
	finishOpening()
	if err != nil {
		release()
		return nil, nil, err
	}
	if waitCtx.Err() != nil {
		release()
		return nil, nil, waitCtx.Err()
	}
	return opened, release, nil
}

func (m *Manager) acquire(ctx context.Context, owner string) (*connection, *actor, error) {
	for {
		m.mu.Lock()
		m.cleanLocked()
		a := m.actors[owner]
		if a == nil || m.closed || !time.Now().Before(a.expires) {
			m.mu.Unlock()
			return nil, nil, ErrUnauthorized
		}
		if len(a.idle) > 0 {
			last := len(a.idle) - 1
			conn := a.idle[last]
			a.idle = a.idle[:last]
			m.mu.Unlock()
			return conn, a, nil
		}
		if a.connections < 2 {
			m.reclaimIdleLocked()
			select {
			case m.slots <- struct{}{}:
				a.connections++
				name, password := a.name, a.password
				m.mu.Unlock()
				conn, err := m.dial(ctx, name, password)
				if err != nil {
					m.mu.Lock()
					a.connections--
					<-m.slots
					m.notifyLocked()
					m.mu.Unlock()
				}
				return conn, a, err
			default:
			}
		}
		wake := m.wake
		m.mu.Unlock()
		select {
		case <-wake:
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		case <-m.ctx.Done():
			return nil, nil, ErrUnavailable
		}
	}
}

func (m *Manager) reserve(ctx context.Context) error {
	for {
		m.mu.Lock()
		m.cleanLocked()
		m.reclaimIdleLocked()
		if m.closed {
			m.mu.Unlock()
			return ErrUnavailable
		}
		select {
		case m.slots <- struct{}{}:
			m.mu.Unlock()
			return nil
		default:
		}
		wake := m.wake
		m.mu.Unlock()
		select {
		case <-wake:
		case <-ctx.Done():
			return ctx.Err()
		case <-m.ctx.Done():
			return ErrUnavailable
		}
	}
}

// A full pool may contain only idle sessions belonging to other users. Free
// one idle connection before making an authenticated user wait for capacity.
func (m *Manager) reclaimIdleLocked() {
	if len(m.slots) < cap(m.slots) {
		return
	}
	var selected *actor
	var oldest *connection
	for _, a := range m.actors {
		for _, conn := range a.idle {
			if oldest == nil || conn.lastUsed.Before(oldest.lastUsed) {
				selected, oldest = a, conn
			}
		}
	}
	if oldest == nil {
		return
	}
	for index, conn := range selected.idle {
		if conn == oldest {
			selected.idle = append(selected.idle[:index], selected.idle[index+1:]...)
			break
		}
	}
	oldest.Close()
	selected.connections--
	<-m.slots
}

func (m *Manager) release(a *actor, conn *connection) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || conn.broken.Load() || !time.Now().Before(a.expires) {
		conn.Close()
		a.connections--
		<-m.slots
	} else {
		conn.SetDeadline(time.Time{})
		conn.lastUsed = time.Now()
		a.idle = append(a.idle, conn)
	}
	m.notifyLocked()
}

func (m *Manager) notifyLocked() { close(m.wake); m.wake = make(chan struct{}) }

func (m *Manager) cleanLocked() {
	now := time.Now()
	for token, value := range m.sessions {
		if !now.Before(value.Expires) {
			delete(m.sessions, token)
		}
	}
	for id, a := range m.actors {
		kept := a.idle[:0]
		for _, conn := range a.idle {
			if m.closed || conn.broken.Load() || !now.Before(a.expires) || now.Sub(conn.lastUsed) > time.Minute {
				conn.Close()
				a.connections--
				<-m.slots
			} else {
				kept = append(kept, conn)
			}
		}
		a.idle = kept
		if !now.Before(a.expires) && a.connections == 0 {
			a.password = ""
			delete(m.actors, id)
		}
	}
}

func (m *Manager) sweep() {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-m.ctx.Done():
			return
		case <-ticker.C:
			m.mu.Lock()
			m.cleanLocked()
			m.notifyLocked()
			m.mu.Unlock()
		}
	}
}

func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	m.cleanLocked()
	m.notifyLocked()
	m.mu.Unlock()
	m.cancel()
	m.workers.Wait()
}
