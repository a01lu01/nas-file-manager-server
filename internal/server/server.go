package server

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/monitor"
	"github.com/a01lu01/nas-file-manager-server/internal/nas"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
	"github.com/a01lu01/nas-file-manager-server/internal/webui"
)

const Version = "0.3.3"

var BuildNumber = "1"

var BuildRevision = "development"

type credentials struct{ principals map[string]config.Principal }
type requestAuth struct {
	principal config.Principal
	hash      [32]byte
	token     string
	name      string
	uid       uint32
	clientID  string
}

type Server struct {
	temporaryGrantIO    sync.Mutex
	liveGrants          sync.Map
	oaTrees             treeCursors
	oaTreeIO            sync.Mutex
	transfers           transferCache
	applicationMounts   []applicationMount
	config              config.Config
	configPath          string
	baseConfig          config.Config
	settingsRevision    string
	mediaFilters        *config.MediaFilters
	mediaSince          map[string]int64
	restartDir          string
	webVolumeRoots      []string
	storageWatches      []watchStatus
	applicationMu       sync.Mutex
	credentialBase      []config.Principal
	roots               map[string]*files.Root
	delegates           map[string]*files.Root
	store               *store.Store
	nas                 *nas.Manager
	accountAdmin        *nas.DSMAdministration
	accountLocks        lockSet
	batchWake           chan struct{}
	batchSecretsMu      sync.Mutex
	batchSecrets        map[string]accountBatchSecret
	sendWelcome         func(context.Context, config.WelcomeMail, string, string, string, []string) error
	monitor             *monitor.Controller
	auth                atomic.Pointer[credentials]
	mux                 *http.ServeMux
	handler             http.Handler
	jobContext          context.Context
	stopJobs            context.CancelFunc
	jobWorkers          sync.WaitGroup
	jobWake             chan struct{}
	activeMutex         sync.Mutex
	activeJobs          map[string]context.CancelFunc
	rootSlots           map[string]chan struct{}
	publicationSlots    map[string]chan struct{}
	uploadLocks         lockSet
	inspectionSlot      chan struct{}
	mediaReaders        chan struct{}
	fleet               nodeFleet
	mediaOutput         *files.Root
	outputMu            sync.Mutex
	outputReaders       map[string]int
	videoShareKey       []byte
	deferredKey         []byte
	videoStreams        chan struct{}
	playbackGate        sync.RWMutex
	shareEgress         shareEgressLimiter
	background          mediaPacing
	autoVideoWake       map[string]chan struct{}
	autoVideoSlot       chan struct{}
	imageTaskNotice     imageTaskNotice
	galleryImageResults galleryImageResults
	galleryQueue        galleryQueue
	coverCache          galleryCoverCache
	watchPruned         atomic.Int64
	shareUnfurls        *shareUnfurls
	callLog             *appCallLog
	nasStatus           *nasStatusSampler
}

func New(c config.Config, configPath string) (*Server, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	c = c.Snapshot()
	s := &Server{config: c, baseConfig: c, configPath: configPath, restartDir: "/run/nfm-restart", roots: map[string]*files.Root{}, delegates: map[string]*files.Root{}, mux: http.NewServeMux(), inspectionSlot: make(chan struct{}, 1), callLog: newAppCallLog(appCallLogCapacity)}
	if c.MediaVerification != nil {
		s.mediaReaders = make(chan struct{}, max(1, c.MediaVerification.MaxReadStreams))
	}
	for _, root := range c.Roots {
		if root.Backend == "nas_smb" {
			continue
		}
		r, err := files.Open(root)
		if err != nil {
			s.Close()
			return nil, errors.New("root_unavailable")
		}
		s.roots[root.ID] = r
	}
	policy := store.UploadEventPolicy{}
	if c.UploadEvents != nil {
		policy = store.UploadEventPolicy{RootIDs: c.UploadEvents.RootIDs, MaxRecords: c.UploadEvents.MaxRecords, RetentionDays: c.UploadEvents.RetentionDays}
	}
	db, err := store.OpenWithUploadEvents(c.DataDirectory, policy)
	if err != nil {
		s.Close()
		return nil, errors.New("database_unavailable")
	}
	s.store = db
	if err := s.loadFleet(); err != nil {
		s.Close()
		return nil, errors.New("media_registry_unavailable")
	}
	settings, raw, err := readConfiguredSettings(context.Background(), db)
	if err == nil {
		binds, _ := watchBindings()
		c, s.webVolumeRoots, s.storageWatches, err = s.resolveStorage(settings, s.volumeCatalog(), true, func(t string) (bool, bool) { return mountedAccess(t, binds) })
	}
	if err != nil {
		s.Close()
		return nil, errors.New("settings_unavailable")
	}
	if c.UploadEvents != nil {
		db.AddUploadEventRoots(c.UploadEvents.RootIDs)
	}
	for _, delegation := range c.UploadDelegations {
		root, err := files.Open(config.Root{ID: delegation.RootID, Backend: "delegated_local", Path: delegation.Path})
		if err != nil {
			s.Close()
			return nil, errors.New("upload_delegation_unavailable")
		}
		s.delegates[delegation.RootID] = root
	}
	if len(s.delegates) > 0 {
		s.deferredKey, err = db.DeferredUploadKey(context.Background())
		if err != nil {
			s.Close()
			return nil, errors.New("upload_delegation_unavailable")
		}
	}
	s.config, s.settingsRevision = c, config.KeyHash(raw)
	s.mediaFilters, s.mediaSince = settings.MediaFilters, settings.MediaSince
	s.shareUnfurls, err = newShareUnfurls(c.ShareUnfurl)
	if err != nil {
		s.Close()
		return nil, errors.New("share_unfurl_credentials_unavailable")
	}
	if c.VideoSharing != nil {
		s.videoShareKey, err = db.VideoShareKey(context.Background())
		if err != nil {
			s.Close()
			return nil, errors.New("video_sharing_unavailable")
		}
		streams := c.VideoSharing.MaxStreams
		if streams == 0 {
			streams = 2
		}
		s.videoStreams = make(chan struct{}, streams)
	}
	if c.MediaVerification != nil && c.MediaVerification.OutputStorage != nil {
		s.mediaOutput, err = openMediaOutputStorage(c.DataDirectory)
		if err != nil {
			s.Close()
			return nil, errors.New("media_output_storage_unavailable")
		}
	}
	s.initApplicationMounts()
	s.credentialBase = slices.Clone(c.Principals)
	registered, _, err := s.readApplicationRegistry(context.Background())
	if err == nil {
		var principals []config.Principal
		principals, err = s.mergedApplicationPrincipals(s.credentialBase, registered)
		if err == nil {
			s.setCredentials(principals)
		}
	}
	if err != nil {
		s.Close()
		return nil, errors.New("application_registry_unavailable")
	}
	if c.NAS != nil {
		s.nas = nas.New(*c.NAS)
	}
	if settings := s.managementSettings(); settings != nil {
		s.accountAdmin, err = nas.NewDSMAdministration(*settings)
		if err != nil {
			s.Close()
			return nil, errors.New("nas_management_unavailable")
		}
		s.sendWelcome = nas.SendWelcome
	}
	s.monitor, err = monitor.New(s.applicationMonitoring(), db)
	if err != nil {
		s.Close()
		return nil, errors.New("monitor_unavailable")
	}
	s.mux.HandleFunc("POST /api/v1/session", s.login)
	s.mux.HandleFunc("GET /api/v1/session", s.session)
	s.mux.HandleFunc("POST /api/v1/session/logout", s.logout)
	s.mux.HandleFunc("GET /api/v1/service", s.serviceInfo)
	s.mux.HandleFunc("GET /api/v1/deployment-binding", s.deploymentBinding)
	s.mux.HandleFunc("GET /.well-known/nas-file-manager", s.deploymentBinding)
	s.mux.HandleFunc("POST /api/v1/client-sessions", s.createClientSession)
	s.mux.HandleFunc("POST /api/v1/client-sessions/revoke", s.revokeClientSession)
	s.mux.HandleFunc("POST /api/v1/directories", s.createDirectory)
	s.mux.HandleFunc("GET /healthz", s.health)
	s.mux.HandleFunc("GET /readyz", s.ready)
	s.mux.HandleFunc("GET /api/v1/capabilities", s.capabilities)
	s.mux.HandleFunc("GET /api/v1/openapi.json", s.specification)
	s.mux.HandleFunc("GET /api/v1/roots", s.listRoots)
	s.mux.HandleFunc("GET /api/v1/admin/galleries/status", s.galleryStatus)
	s.mux.HandleFunc("POST /api/v1/admin/galleries/clear-covers", s.clearGalleryCovers)
	s.mux.HandleFunc("GET /api/v1/galleries", s.listGalleries)
	s.mux.HandleFunc("GET /api/v1/galleries/{id}/entries", s.galleryEntries)
	s.mux.HandleFunc("GET /api/v1/gallery-albums", s.galleryAlbums)
	s.mux.HandleFunc("GET /api/v1/galleries/{id}/albums/{album}/cover", s.galleryCover)
	s.mux.HandleFunc("POST /api/v1/galleries/{id}/scan", s.requestGalleryScan)
	s.mux.HandleFunc("POST /api/v1/galleries/{id}/albums/{album}/reading", s.saveGalleryReading)
	s.mux.HandleFunc("GET /api/v1/galleries/{id}/albums/{album}/derived-image", s.galleryDerivedImage)
	s.mux.HandleFunc("POST /api/v1/media-worker/gallery-images/claim", s.claimGalleryImage)
	s.mux.HandleFunc("GET /api/v1/media-worker/gallery-images/{id}/source", s.readGalleryImageSource)
	s.mux.HandleFunc("PUT /api/v1/media-worker/gallery-images/{id}/result", s.writeGalleryImageResult)
	s.mux.HandleFunc("POST /api/v1/files/heif-export", s.queueHEIFExport)
	s.mux.HandleFunc("GET /api/v1/files/media-encode/options", s.fileMediaEncodeOptions)
	s.mux.HandleFunc("POST /api/v1/files/media-encode", s.queueFileMediaEncoding)
	s.mux.HandleFunc("POST /api/v1/media-tasks/{id}/place", s.submitMediaPlacement)
	s.mux.HandleFunc("POST /api/v1/media-tasks/{id}/publish-placement", s.publishMediaPlacement)
	s.mux.HandleFunc("POST /api/v1/media-worker/gallery-images/{id}/result", s.writeGalleryImageResult)
	s.mux.HandleFunc("GET /api/v1/files", s.listFiles)
	s.mux.HandleFunc("GET /api/v1/files/stat", s.statFile)
	s.mux.HandleFunc("GET /api/v1/files/content", s.readFile)
	s.mux.HandleFunc("POST /api/v1/files/resolve", s.oaResolve)
	s.mux.HandleFunc("GET /api/v1/oa/attachments/{attachment}/versions", s.attachmentVersions)
	s.mux.HandleFunc("GET /api/v1/oa/attachments/{attachment}/versions/{number}/content", s.attachmentVersions)
	s.mux.HandleFunc("POST /api/v1/oa/attachments/{attachment}/versions/{number}/restore", s.attachmentVersions)
	s.mux.HandleFunc("POST /api/v1/oa/files", s.bindReference)
	s.mux.HandleFunc("GET /api/v1/oa/files/{file}", s.getReference)
	s.mux.HandleFunc("GET /api/v1/oa/files/{file}/content", s.getReference)
	s.mux.HandleFunc("POST /api/v1/oa/uploads", s.oaRegister)
	s.mux.HandleFunc("GET /api/v1/oa/uploads/{batch}", s.oaBatch)
	s.mux.HandleFunc("POST /api/v1/oa/uploads/{batch}/cancel", s.oaBatch)
	s.mux.HandleFunc("POST /api/v1/transfer-tickets/batch", s.oaTicketBatch)
	s.mux.HandleFunc("POST /api/v1/transfer-tickets", s.oaTicket)
	s.mux.HandleFunc("DELETE /api/v1/transfer-tickets/{ticket}", s.oaRevoke)
	s.mux.HandleFunc("GET /api/v1/direct/{ticket}", s.oaDirect)
	s.mux.HandleFunc("PUT /api/v1/direct/{ticket}", s.oaDirect)
	s.mux.HandleFunc("POST /api/v1/direct/{ticket}", s.oaDirect)
	s.mux.HandleFunc("OPTIONS /api/v1/direct/{ticket}", s.oaDirect)
	s.mux.HandleFunc("GET /api/v1/shares", s.listManagedShares)
	s.mux.HandleFunc("POST /api/v1/shares/{id}/revoke", s.revokeManagedShare)
	s.mux.HandleFunc("GET /api/v1/files/share", s.fileShareOptions)
	s.mux.HandleFunc("POST /api/v1/files/share", s.shareFile)
	s.mux.HandleFunc("POST /api/v1/folder-shares/revoke", s.revokeFolderShare)
	s.mux.HandleFunc("POST /api/v1/image-shares/revoke", s.revokeImageShare)
	s.mux.HandleFunc("POST /api/v1/admin/reload", s.reload)
	s.mux.HandleFunc("GET /api/v1/admin/settings", s.getSettings)
	s.mux.HandleFunc("GET /api/v1/admin/settings/folders", s.settingsFolders)
	s.mux.HandleFunc("GET /api/v1/admin/settings/share-address/ddns", s.getShareAddressDDNS)
	s.mux.HandleFunc("GET /api/v1/nas/status", s.getNASStatus)
	s.mux.HandleFunc("GET /api/v1/nas/accounts/capabilities", s.accountCapabilities)
	s.mux.HandleFunc("GET /api/v1/nas/permission-history", s.oaHistory)
	s.mux.HandleFunc("GET /api/v1/nas/accounts/{name}/expiration", s.oaExpiration)
	s.mux.HandleFunc("GET /api/v1/nas/groups/{name}", s.oaGroup)
	s.mux.HandleFunc("POST /api/v1/nas/accounts/{name}/expiration", s.oaExpiration)
	s.mux.HandleFunc("POST /api/v1/nas/groups/{name}", s.oaGroup)
	s.mux.HandleFunc("POST /api/v1/nas/groups", s.oaGroup)
	s.mux.HandleFunc("GET /api/v1/nas/accounts/{name}/last-login", s.oaLastLogin)
	s.mux.HandleFunc("POST /api/v1/nas/notice-batches/preview", s.oaBroadcast)
	s.mux.HandleFunc("POST /api/v1/nas/notice-batches", s.oaBroadcast)
	s.mux.HandleFunc("GET /api/v1/files/search", s.oaTree)
	s.mux.HandleFunc("GET /api/v1/files/archive", s.oaTree)
	s.mux.HandleFunc("GET /api/v1/files/training/{id}", s.oaCourse)
	s.mux.HandleFunc("GET /api/v1/files/training/{id}/cover", s.oaCourse)
	s.mux.HandleFunc("POST /api/v1/files/training/{id}/play", s.oaCourse)
	s.mux.HandleFunc("POST /api/v1/files/training/{id}/progress", s.oaCourse)
	s.mux.HandleFunc("POST /api/v1/files/training/{id}/records", s.oaCourse)
	s.mux.HandleFunc("GET /api/v1/nas/groups", s.listNASGroups)
	s.mux.HandleFunc("GET /api/v1/nas/accounts", s.listNASAccounts)
	s.mux.HandleFunc("POST /api/v1/nas/account-lookup", s.lookupAccounts)
	s.mux.HandleFunc("POST /api/v1/nas/account-availability", s.accountAvailability)
	s.mux.HandleFunc("POST /api/v1/nas/accounts", s.createNASAccount)
	s.mux.HandleFunc("GET /api/v1/nas/account-openings", s.getAccountOpening)
	s.mux.HandleFunc("POST /api/v1/nas/account-openings/retry-mail", s.retryAccountOpeningMail)
	s.mux.HandleFunc("POST /api/v1/nas/account-batches/preview", s.previewNASAccountBatch)
	s.mux.HandleFunc("POST /api/v1/nas/account-batches", s.createNASAccountBatch)
	s.mux.HandleFunc("GET /api/v1/nas/account-batches", s.listNASAccountBatches)
	s.mux.HandleFunc("GET /api/v1/nas/account-batches/{id}", s.getNASAccountBatch)
	s.mux.HandleFunc("POST /api/v1/nas/account-batches/{id}/cancel", s.cancelNASAccountBatch)
	s.mux.HandleFunc("POST /api/v1/nas/account-batches/{id}/items/{item}/retry", s.retryNASAccountBatchItem)
	s.mux.HandleFunc("POST /api/v1/nas/account-batches/{id}/items/{item}/retry-mail", s.retryAccountBatchMail)
	s.mux.HandleFunc("GET /api/v1/nas/accounts/{name}", s.getNASAccount)
	s.mux.HandleFunc("POST /api/v1/nas/accounts/{name}/group", s.setNASAccountGroup)
	s.mux.HandleFunc("POST /api/v1/nas/accounts/{name}/groups", s.oaGroups)
	s.mux.HandleFunc("POST /api/v1/nas/accounts/{name}/notice", s.oaNotify)
	s.mux.HandleFunc("GET /api/v1/nas/mail-records", s.oaMailRecords)
	s.mux.HandleFunc("GET /api/v1/webhook-deliveries", s.hookHistory)
	s.mux.HandleFunc("GET /api/v1/nas/accounts/{name}/access", s.oaAccountAccess)
	s.mux.HandleFunc("POST /api/v1/nas/accounts/{name}/profile", s.setNASAccountProfile)
	s.mux.HandleFunc("POST /api/v1/nas/accounts/{name}/state", s.setNASAccountState)
	s.mux.HandleFunc("POST /api/v1/nas/accounts/{name}/{operation}/retry-mail", s.retryChangeNotice)
	s.mux.HandleFunc("POST /api/v1/nas/temporary-grants", s.tempGrant)
	s.mux.HandleFunc("GET /api/v1/nas/temporary-grants/{grant}", s.tempGrant)
	s.mux.HandleFunc("DELETE /api/v1/nas/temporary-grants/{grant}", s.tempGrant)
	s.mux.HandleFunc("GET /api/v1/nas/files/acl", s.getNASFileACL)
	s.mux.HandleFunc("POST /api/v1/nas/files/acl", s.submitNASFileACL)
	s.mux.HandleFunc("GET /api/v1/nas/shares/{share}/permissions", s.nasSharePermissions)
	s.mux.HandleFunc("POST /api/v1/nas/shares/{share}/permissions", s.nasSharePermissions)
	s.mux.HandleFunc("POST /api/v1/admin/settings", s.saveSettings)
	s.mux.HandleFunc("POST /api/v1/admin/settings/restart", s.restartSettings)
	s.mux.HandleFunc("GET /api/v1/admin/applications", s.listApplications)
	s.mux.HandleFunc("GET /api/v1/admin/application-calls", s.listApplicationCalls)
	s.mux.HandleFunc("POST /api/v1/admin/applications", s.saveApplication)
	s.mux.HandleFunc("POST /api/v1/file-deletions", s.submitDeletion)
	s.mux.HandleFunc("POST /api/v1/file-copies", s.submitCopy)
	s.mux.HandleFunc("POST /api/v1/file-moves", s.submitMove)
	s.mux.HandleFunc("GET /api/v1/jobs", s.listJobs)
	s.mux.HandleFunc("GET /api/v1/task-activity", s.listTaskActivity)
	s.mux.HandleFunc("GET /api/v1/jobs/{id}", s.getJob)
	s.mux.HandleFunc("POST /api/v1/jobs/{id}/cancel", s.cancelJob)
	s.mux.HandleFunc("POST /api/v1/uploads", s.registerUpload)
	s.mux.HandleFunc("GET /api/v1/uploads", s.listUploads)
	s.mux.HandleFunc("GET /api/v1/upload-events", s.listUploadEvents)
	s.mux.HandleFunc("GET /api/v1/file-monitoring", s.monitoringStatus)
	s.mux.HandleFunc("GET /api/v1/file-monitoring/candidates", s.monitoringCandidates)
	s.mux.HandleFunc("POST /api/v1/file-monitoring/resume", s.resumeMonitoring)
	s.mux.HandleFunc("GET /api/v1/file-monitoring/changes", s.monitoringChanges)
	s.mux.HandleFunc("POST /api/v1/file-monitoring/candidates/{id}/inspect", s.inspectCandidate)
	s.mux.HandleFunc("POST /api/v1/videos", s.registerVideo)
	s.mux.HandleFunc("GET /api/v1/videos", s.listVideos)
	s.mux.HandleFunc("GET /api/v1/videos/{id}", s.getVideo)
	s.mux.HandleFunc("POST /api/v1/videos/{id}/verify", s.verifyVideo)
	s.mux.HandleFunc("POST /api/v1/videos/{id}/relocate", s.relocateVideo)
	s.mux.HandleFunc("GET /api/v1/videos/{id}/publication", s.getVideoPublication)
	s.mux.HandleFunc("POST /api/v1/videos/{id}/publication", s.publishVideo)
	s.mux.HandleFunc("POST /api/v1/videos/{id}/share", s.createVideoShare)
	s.mux.HandleFunc("POST /api/v1/videos/{id}/share/revoke", s.revokeVideoShare)
	s.mux.HandleFunc("GET /s/{token}", s.serveVideoShare)
	s.mux.HandleFunc("GET /share-brand.png", s.serveShareBrand)
	s.mux.HandleFunc("POST /integrations/slack/events", s.slackUnfurl)
	s.mux.HandleFunc("POST /integrations/teams/messages", s.teamsUnfurl)
	s.mux.HandleFunc("POST /s/{token}/access", s.openShareEntrance)
	s.mux.HandleFunc("POST /api/v1/shares/{id}/access", s.changeShareAccess)
	s.mux.HandleFunc("GET /play/{token}", s.serveVideoPlayback)
	s.mux.HandleFunc("GET /folder-content/{token}", s.serveFolderContent)
	s.mux.HandleFunc("GET /image-content/{token}", s.serveImageBytes)
	s.mux.HandleFunc("GET /share-player.js", serveSharePlayer)
	s.mux.HandleFunc("GET /share-statistics.js", serveShareStatisticsJS)
	s.mux.HandleFunc("POST /s/{token}/progress", s.saveWatchingProgress)
	s.mux.HandleFunc("GET /api/v1/shares/{id}/statistics", s.getShareStatistics)
	s.mux.HandleFunc("GET /api/v1/videos/{id}/replacement", s.getVideoReplacement)
	s.mux.HandleFunc("POST /api/v1/videos/{id}/replacement", s.proposeVideoReplacement)
	s.mux.HandleFunc("POST /api/v1/videos/{id}/replacement/keep", s.keepVideoVersion)
	s.mux.HandleFunc("POST /api/v1/videos/{id}/replacement/reopen", s.reopenVideoReplacement)
	s.mux.HandleFunc("GET /api/v1/videos/{id}/replacement/checks", s.getMediaCheck)
	s.mux.HandleFunc("POST /api/v1/videos/{id}/replacement/checks", s.queueMediaCheck)
	s.mux.HandleFunc("POST /api/v1/videos/{id}/replacement/checks/{check}/cancel", s.cancelMediaCheck)
	s.mux.HandleFunc("POST /api/v1/videos/{id}/encoding/checks", s.queueMediaEncoding)
	s.mux.HandleFunc("POST /api/v1/media-worker/node/heartbeat", s.nodeHeartbeat)
	s.mux.HandleFunc("POST /api/v1/media-checks/{id}/yield", s.yieldMediaCheck)
	s.mux.HandleFunc("GET /api/v1/admin/media-center", s.mediaCenter)
	s.mux.HandleFunc("POST /api/v1/admin/media-center/history", s.mediaHistory)
	s.mux.HandleFunc("GET /api/v1/admin/media-center/storage", s.mediaStorage)
	s.mux.HandleFunc("POST /api/v1/admin/media-center/storage", s.reclaimMediaStorage)
	s.mux.HandleFunc("POST /api/v1/admin/media-center", s.manageMedia)
	s.mux.HandleFunc("GET /api/v1/media-checks/queue-summary", s.mediaQueueSummary)
	s.mux.HandleFunc("POST /api/v1/media-checks/claim", s.claimMediaCheck)
	s.mux.HandleFunc("GET /api/v1/media-tasks", s.listAutomaticMedia)
	s.mux.HandleFunc("GET /api/v1/media-tasks/{id}", s.mediaReviewDetails)
	s.mux.HandleFunc("GET /api/v1/media-tasks/{id}/preview", s.previewAutomaticMedia)
	s.mux.HandleFunc("POST /api/v1/media-tasks/{id}/retry-mail", s.retryReviewMail)
	s.mux.HandleFunc("POST /api/v1/media-tasks/{id}/discard", s.discardMediaOutput)
	s.mux.HandleFunc("GET /api/v1/media-tasks/{id}/delete-output", s.deleteSavedOutput)
	s.mux.HandleFunc("POST /api/v1/media-tasks/{id}/delete-output", s.deleteSavedOutput)
	s.mux.HandleFunc("POST /api/v1/media-tasks/{id}/review", s.decideAutomaticMedia)
	s.mux.HandleFunc("POST /api/v1/media-checks/{id}/renew", s.renewMediaCheck)
	s.mux.HandleFunc("POST /api/v1/media-checks/{id}/report", s.reportMediaCheck)
	s.mux.HandleFunc("POST /api/v1/media-checks/{id}/output", s.reserveMediaOutput)
	s.mux.HandleFunc("GET /api/v1/media-checks/{id}/output", s.getMediaOutput)
	s.mux.HandleFunc("PUT /api/v1/media-checks/{id}/output/content", s.writeMediaOutput)
	s.mux.HandleFunc("GET /api/v1/media-checks/{id}/output/content", s.readMediaOutput)
	s.mux.HandleFunc("GET /api/v1/media-checks/{id}/inputs/{input}", s.readMediaCheckInput)
	s.mux.HandleFunc("GET /api/v1/uploads/{id}", s.getUpload)
	s.mux.HandleFunc("PUT /api/v1/uploads/{id}/content", s.writeUpload)
	s.mux.HandleFunc("POST /api/v1/uploads/{id}/complete", s.completeUpload)
	s.mux.HandleFunc("POST /api/v1/uploads/{id}/cancel", s.cancelUpload)
	s.mux.HandleFunc("POST /api/v1/protocol-uploads", s.registerProtocolUpload)
	s.mux.HandleFunc("POST /api/v1/protocol-uploads/deferred", s.issueDeferredUpload)
	s.mux.HandleFunc("POST /api/v1/protocol-uploads/deferred/complete", s.completeDeferredUpload)
	s.mux.HandleFunc("POST /api/v1/protocol-uploads/deferred/cleanup", s.cleanupDeferredUpload)
	s.mux.HandleFunc("GET /api/v1/protocol-uploads", s.listProtocolUploads)
	s.mux.HandleFunc("GET /api/v1/protocol-uploads/{id}", s.getProtocolUpload)
	s.mux.HandleFunc("POST /api/v1/protocol-uploads/{id}/complete", s.completeProtocolUpload)
	s.mux.HandleFunc("POST /api/v1/protocol-uploads/{id}/cancel", s.cancelProtocolUpload)
	s.mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) { fail(w, r, "not_found") })
	revision := strings.TrimPrefix(BuildRevision, "snapshot-")
	shortRev := revision[:min(len(revision), 12)]
	displayVersion := Version + "+" + shortRev
	if BuildNumber != "" {
		displayVersion = Version + "+build." + BuildNumber + "." + shortRev
	}
	s.mux.Handle("/", webui.Handler(displayVersion))
	s.handler = s.mux
	if c.PublicURL != "" {
		public, _ := url.Parse(c.PublicURL)
		base := strings.TrimSuffix(public.Path, "/")
		if base != "" {
			prefixed := http.NewServeMux()
			prefixed.Handle(base+"/", http.StripPrefix(base, s.mux))
			prefixed.HandleFunc("GET /.well-known/nas-file-manager", s.deploymentBinding)
			prefixed.HandleFunc("GET /healthz", s.health)
			prefixed.HandleFunc("GET /readyz", s.ready)
			s.handler = prefixed
		}
	}
	if err := s.initHooks(); err != nil {
		s.Close()
		return nil, errors.New("webhook_configuration_unavailable")
	}
	s.startJobs()
	if s.autoReclaimEnabled() {
		s.jobWorkers.Go(s.autoReclaimLoop)
	}
	s.nasStatus = newNASStatusSampler(newNASStatusSource(s.nasVolumeTargets()))
	s.jobWorkers.Go(func() { s.nasStatus.run(s.jobContext) })
	s.jobWorkers.Go(s.runIntakeMaintenance)
	if s.accountAdmin != nil {
		s.jobWorkers.Go(s.runGrantRecovery)
	}
	if len(c.Webhooks) > 0 {
		s.jobWorkers.Go(s.runHooks)
	}
	s.startAccountBatchWorker()
	if s.shareUnfurls != nil && s.shareUnfurls.slack != nil {
		s.jobWorkers.Go(s.runSlackUnfurls)
	}
	s.startAutomaticVideoReplacements()
	if c.MediaVerification != nil && c.SMTPSettings() != nil && (c.MediaVerification.ReviewMailTo != "" || s.mediaFilters.Options() != nil) {
		s.jobWorkers.Go(s.runMediaReviewMail)
	}
	return s, nil
}

func (s *Server) setCredentials(principals []config.Principal) {
	state := &credentials{principals: map[string]config.Principal{}}
	for _, principal := range principals {
		state.principals[principal.ID] = principal
	}
	s.auth.Store(state)
}

func (s *Server) Close() error {
	s.oaTrees.close()
	if s.stopJobs != nil {
		s.stopJobs()
		s.jobWorkers.Wait()
	}
	if s.monitor != nil {
		s.monitor.Close()
	}
	if s.accountAdmin != nil {
		s.accountAdmin.Close()
	}
	if s.nas != nil {
		s.nas.Close()
	}
	for _, root := range s.roots {
		root.Close()
	}
	for _, root := range s.delegates {
		root.Close()
	}
	if s.mediaOutput != nil {
		s.mediaOutput.Close()
	}
	if s.store != nil {
		return s.store.Close()
	}
	return nil
}

type requestIDKey struct{}

type responseState struct {
	http.ResponseWriter
	started bool
	status  int
}

func (w *responseState) WriteHeader(status int) {
	w.started = true
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}
func (w *responseState) Write(body []byte) (int, error) {
	if !w.started {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(body)
}
func (w *responseState) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	state := &responseState{ResponseWriter: w}
	w = state
	id := store.ID()
	trace := &appCallTrace{}
	w.Header().Set("X-Request-ID", id)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	ctxWithReq := context.WithValue(r.Context(), requestIDKey{}, id)
	ctxWithTrace := context.WithValue(ctxWithReq, appCallTraceKey{}, trace)
	r = r.WithContext(ctxWithTrace)
	if r.Method == http.MethodPost || r.Method == http.MethodPut || r.Method == http.MethodPatch || r.Method == http.MethodDelete {
		ctx, cancel := files.Deadline(r.Context())
		defer cancel()
		r = r.WithContext(ctx)
		deadline, _ := ctx.Deadline()
		controller := http.NewResponseController(w)
		controller.SetReadDeadline(deadline)
		defer controller.SetReadDeadline(time.Time{})
	}
	defer func() {
		s.finishPermission(trace, state.status)
		s.recordAppCall(r, trace, id, started, state.status)
	}()
	defer func() {
		if recover() != nil {
			if state.started {
				panic(http.ErrAbortHandler)
			}
			fail(w, r, "internal_error")
		}
	}()
	if !strings.Contains(r.URL.Path, "/api/v1/media-checks/") && (r.Header.Get("Range") != "" || r.ContentLength > 65536 || r.ContentLength < 0 || strings.HasSuffix(r.URL.Path, "/content") || strings.Contains(r.URL.Path, "/uploads/") || strings.Contains(r.URL.Path, "/stream")) {
		defer s.background.foreground(s.mediaFilters.Options())()
		defer s.monitor.Foreground()()
	}
	s.handler.ServeHTTP(w, r)
}

func send(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(value)
}

func fail(w http.ResponseWriter, r *http.Request, code string) {
	failField(w, r, code, "", "")
}

func failField(w http.ResponseWriter, r *http.Request, code, field, reason string) {
	status := http.StatusServiceUnavailable
	switch code {
	case "unauthorized":
		status = http.StatusUnauthorized
	case "permission_denied", "origin_not_allowed":
		status = http.StatusForbidden
	case "not_found", "job_record_unavailable":
		status = http.StatusNotFound
	case "invalid_storage_watch", "invalid_request", "invalid_path", "request_interrupted", "invalid_share_address":
		status = http.StatusBadRequest
	case "share_rules_conflict", "restart_busy", "conflict", "source_changed", "idempotency_conflict", "restart_required", "active_transfer", "offset_mismatch", "upload_incomplete", "upload_result_uncertain", "operation_result_uncertain", "candidate_not_ready", "video_mapping_changed", "video_source_mismatch", "video_inspection_required", "video_location_unavailable", "video_replacement_output_in_use", "video_replacement_pending", "video_replacement_kept", "video_replacement_output_unavailable":
		status = http.StatusConflict
	case "mime_not_allowed", "extension_mismatch", "size_mismatch", "invalid_document_structure", "expanded_size_exceeded", "unsupported_file_type", "capability_unavailable", "nas_management_rejected", "video_format_required", "video_replacement_mp4_required", "media_report_invalid":
		status = http.StatusUnprocessableEntity
	case "precondition_failed":
		status = http.StatusPreconditionFailed
	case "media_check_lease_lost", "media_check_active", "media_check_candidate_required", "media_check_owner_unavailable", "media_check_unavailable", "media_report_conflict", "media_output_changed", "media_output_not_ready", "video_publication_unavailable":
		status = http.StatusConflict
	case "media_check_invalid_range":
		status = http.StatusRequestedRangeNotSatisfiable
	case "session_expired", "event_cursor_expired":
		status = http.StatusGone
	case "too_large":
		status = http.StatusRequestEntityTooLarge
	case "queue_full":
		status = http.StatusTooManyRequests
	case "timeout":
		status = http.StatusGatewayTimeout
	case "cancelled":
		status = 499
	case "internal_error":
		status = http.StatusInternalServerError
	}
	detail := map[string]string{"code": code}
	if field != "" {
		detail["field"] = field
	}
	if reason != "" {
		detail["reason"] = reason
	}
	setCallError(r, code, field)
	send(w, status, map[string]any{"error": detail, "request_id": r.Context().Value(requestIDKey{})})
}

func decode(w http.ResponseWriter, r *http.Request, target any) bool {
	return decodeLimit(w, r, target, 64<<10)
}

func decodeLimit(w http.ResponseWriter, r *http.Request, target any, limit int64) bool {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(target); err != nil {
		fail(w, r, "invalid_request")
		return false
	}
	if err := d.Decode(new(any)); err != io.EOF {
		fail(w, r, "invalid_request")
		return false
	}
	return true
}

func (s *Server) authenticate(w http.ResponseWriter, r *http.Request) (requestAuth, bool) {
	value := r.Header.Get("Authorization")
	if value == "" && s.nas != nil {
		cookie, err := r.Cookie(sessionCookie)
		if err == nil {
			session, ok := s.nas.Lookup(cookie.Value)
			if ok && session.ClientID == "" {
				if !s.settingsUser(session.Name) {
					s.nas.Logout(cookie.Value)
					fail(w, r, "permission_denied")
					return requestAuth{}, false
				}
				if !s.sameOrigin(r) {
					fail(w, r, "origin_not_allowed")
					return requestAuth{}, false
				}
				if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Header.Get("X-NFM-Request") != "1" {
					fail(w, r, "permission_denied")
					return requestAuth{}, false
				}
				return requestAuth{principal: s.webPrincipal(session), token: cookie.Value, name: session.Name, uid: session.UID}, true
			}
		}
	}
	if !strings.HasPrefix(value, "Bearer ") || len(value) > 256 {
		if value != "" || shouldRecordAnonymousAPICall(r) {
			setCallAuth(r, "anonymous", "unknown", true)
			setCallStage(r, "auth")
		}
		fail(w, r, "unauthorized")
		return requestAuth{}, false
	}
	token := strings.TrimPrefix(value, "Bearer ")
	if strings.HasPrefix(token, "nfm-session.") {
		if s.nas != nil {
			value := strings.TrimPrefix(token, "nfm-session.")
			session, ok := s.nas.Lookup(value)
			if ok && session.ClientID != "" && session.ClientID == r.Header.Get("X-NFM-Client") {
				return requestAuth{principal: session.Principal, token: value, name: session.Name, uid: session.UID, clientID: session.ClientID}, true
			}
		}
		fail(w, r, "unauthorized")
		return requestAuth{}, false
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 || parts[0] != "nfm" || !config.ValidID(parts[1]) || len(parts[2]) < 32 {
		setCallAuth(r, "application", "unknown", true)
		setCallStage(r, "auth")
		fail(w, r, "unauthorized")
		return requestAuth{}, false
	}
	principal, ok := s.credential(parts[1])
	expected, _ := hex.DecodeString(principal.KeySHA256)
	if len(expected) != 32 {
		expected = make([]byte, 32)
	}
	actual := sha256.Sum256([]byte(token))
	match := subtle.ConstantTimeCompare(actual[:], expected)
	if !ok || !principal.Enabled || match != 1 {
		appID := "unknown"
		if ok && principal.ID != "" {
			appID = principal.ID
		}
		setCallAuth(r, "application", appID, true)
		setCallStage(r, "auth")
		fail(w, r, "unauthorized")
		return requestAuth{}, false
	}
	setCallAuth(r, principal.Kind, principal.ID, principal.Kind == "application")
	return requestAuth{principal: principal, hash: actual, name: principal.ID}, true
}

func (s *Server) active(auth requestAuth, rootID, permission string) bool {
	if auth.token != "" {
		session, ok := s.nas.Lookup(auth.token)
		return ok && session.ClientID == auth.clientID && permitted(s.webPrincipal(session), rootID, permission)
	}
	principal, ok := s.auth.Load().principals[auth.principal.ID]
	if !ok || !principal.Enabled || principal.Kind == "worker" || !permitted(principal, rootID, permission) {
		return false
	}
	expected, _ := hex.DecodeString(principal.KeySHA256)
	return len(expected) == 32 && subtle.ConstantTimeCompare(auth.hash[:], expected) == 1
}

func permitted(principal config.Principal, rootID, permission string) bool {
	if !principal.Enabled {
		return false
	}
	for _, grant := range principal.Grants {
		if grant.RootID == rootID {
			for _, p := range grant.Permissions {
				if p == permission {
					return true
				}
			}
		}
	}
	return false
}

func (s *Server) authorizedRoot(w http.ResponseWriter, r *http.Request, permission string) (*files.Root, requestAuth, func(), bool) {
	auth, ok := s.authenticate(w, r)
	if !ok {
		return nil, requestAuth{}, nil, false
	}
	id := r.URL.Query().Get("root")
	setCallRoot(r, id)
	setCallStage(r, "authorize")
	if auth.principal.Kind == "worker" || !permitted(auth.principal, id, permission) {
		cause, hint := s.classifyRootDeny(auth, id, permission)
		setCallPermissionDeny(r, cause, hint)
		fail(w, r, "permission_denied")
		return nil, requestAuth{}, nil, false
	}
	if s.invalidMountPath(id, r.URL.Query().Get("path")) {
		fail(w, r, "invalid_path")
		return nil, requestAuth{}, nil, false
	}
	root, release, err := s.openRoot(r.Context(), auth.principal, id)
	if err != nil {
		if files.Code(err) == "permission_denied" {
			cause, hint := s.classifyRootDeny(auth, id, permission)
			if cause == "unknown" {
				cause, hint = "service_account_fs", "check_service_account_acl"
			}
			setCallPermissionDeny(r, cause, hint)
		}
		fail(w, r, files.Code(err))
		return nil, requestAuth{}, nil, false
	}
	return root, auth, release, true
}

func requestPath(w http.ResponseWriter, r *http.Request, allowRoot bool) (string, bool) {
	name, err := files.Path(r.URL.Query().Get("path"), allowRoot)
	if err != nil {
		fail(w, r, "invalid_path")
		return "", false
	}
	return name, true
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	send(w, http.StatusOK, map[string]any{"status": "ok", "version": Version, "build": BuildNumber, "api_version": 1, "revision": BuildRevision})
}

func (s *Server) ready(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.store.Ping(ctx); err != nil {
		fail(w, r, "storage_failure")
		return
	}
	if token := r.Header.Get("X-NFM-Restart"); token != "" {
		if !s.sameOrigin(r) || !validReceipt(token) {
			fail(w, r, "invalid_request")
			return
		}
		send(w, http.StatusOK, map[string]string{"status": "ok", "restart": s.restartResult(ctx, token)})
		return
	}
	s.health(w, r)
}

func (s *Server) capabilities(w http.ResponseWriter, r *http.Request) {
	auth, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	capabilities := []string{}
	for _, grant := range auth.principal.Grants {
		if root, exists := s.definition(grant.RootID); exists {
			capabilities = append(capabilities, s.rootCapabilities(auth, root)...)
		}
	}
	if worker, ok := s.mediaWorker(auth); ok {
		if nodeProtocol(worker) {
			capabilities = append(capabilities, "media.worker.node.v1", "media.worker.task_filter.v1")
			if worker.NodeProtocol == "managed" {
				capabilities = append(capabilities, "media.worker.execution.v1", "media.worker.videotoolbox.v1")
			}
		}
		capabilities = append(capabilities, "media.verification.worker", "media.verification.report")
		if slices.ContainsFunc(worker.RootIDs, func(root string) bool {
			return s.config.FileMonitoring.AutomaticMediaFor(root) != nil
		}) {
			capabilities = append(capabilities, "media.assessment.worker")
		}
		if s.mediaOutput != nil {
			capabilities = append(capabilities, "media.verification.output", "media.automatic_encoding.worker")
		}
	}
	if auth.principal.Kind == "administrator" {
		capabilities = append(capabilities, "credentials.reload")
	}
	if s.nasStatusAllowed(auth) {
		capabilities = append(capabilities, "nas.status.read")
	}
	slices.Sort(capabilities)
	capabilities = slices.Compact(capabilities)
	send(w, http.StatusOK, map[string]any{"api_version": 1, "version": Version, "build": BuildNumber, "max_upload_bytes": s.config.MaxUploadBytes, "max_chunk_bytes": 8 << 20, "instance_id": s.store.InstanceID,
		"identity_model": map[bool]string{true: "nas_user_smb", false: "explicit_service_delegation"}[auth.token != ""], "nas_user_authentication": s.nas != nil,
		"capabilities": capabilities})
}

func (s *Server) listRoots(w http.ResponseWriter, r *http.Request) {
	auth, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	roots := []map[string]any{}
	for _, root := range s.config.Roots {
		for _, grant := range auth.principal.Grants {
			if grant.RootID == root.ID {
				_, monitored := s.monitor.Status(root.ID)
				item := map[string]any{"monitoring": monitored, "id": root.ID, "label": root.Label, "backend": root.Backend,
					"read_only": root.ReadOnly, "permissions": grant.Permissions, "revision": rootRevision(s.roots[root.ID]),
					"video_sharing": s.videoSharingActive(auth, root.ID), "video_publishing": s.videoManagementActive(auth, root.ID),
					"capabilities": s.rootCapabilities(auth, root)}
				if auth.usesApplicationKey() {
					item["locations"] = s.applicationLocations(root.ID)
				}
				if auth.clientID != "" && s.config.ClientDiscovery != nil {
					item["protocol_mappings"] = s.config.ClientDiscovery.RootMappings(root)
				}
				roots = append(roots, item)
			}
		}
	}
	reply := map[string]any{"roots": s.applicationCatalogue(auth, roots)}
	if len(s.config.Volumes) != 0 {
		volumes := make([]config.Volume, 0, len(s.config.Volumes))
		for _, definition := range s.config.Volumes {
			volume := config.Volume{ID: definition.ID, Label: definition.Label}
			for _, location := range definition.Locations {
				if permitted(auth.principal, location.RootID, "list") {
					volume.Locations = append(volume.Locations, location)
				}
			}
			if auth.usesApplicationKey() {
				for _, m := range s.applicationMounts {
					if m.volumeID == definition.ID && permitted(auth.principal, m.id, "list") {
						volume.Locations = append(volume.Locations, config.VolumeLocation{RootID: m.id, Path: m.label})
					}
				}
			}
			if len(volume.Locations) != 0 {
				volumes = append(volumes, volume)
			}
		}
		reply["volumes"] = volumes
	}
	send(w, http.StatusOK, reply)
}

func (s *Server) listFiles(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	r = r.WithContext(ctx)
	root, auth, release, ok := s.authorizedRoot(w, r, "list")
	if !ok {
		return
	}
	defer release()
	name, ok := requestPath(w, r, true)
	if !ok {
		return
	}
	limit := 100
	if value := r.URL.Query().Get("limit"); value != "" {
		var err error
		limit, err = strconv.Atoi(value)
		if err != nil || limit < 1 || limit > 200 {
			fail(w, r, "invalid_request")
			return
		}
	}
	filter, valid := requestedFilter(r)
	if !valid {
		fail(w, r, "invalid_request")
		return
	}
	mount := s.isApplicationMount(root.Config.ID)
	include := func(child string, dir bool) bool {
		return (!mount || safeWatchDirectory(child)) && filter.matches(child, dir)
	}
	setCallStage(r, "list")
	items, more, err := root.ListMatching(ctx, name, r.URL.Query().Get("after"), limit, include, strings.Compare)
	if err != nil {
		if files.Code(err) == "permission_denied" {
			setCallPermissionDeny(r, "service_account_fs", "check_service_account_acl")
		}
		fail(w, r, files.Code(err))
		return
	}
	next := ""
	if more && len(items) > 0 {
		next = items[len(items)-1].Name
	}
	reply := map[string]any{"items": items, "next_after": next, "more": more, "ordering": "filename_codepoint"}
	if r.URL.Query().Get("video_mappings") == "1" && s.videoSharingActive(auth, root.Config.ID) && s.videoManagementActive(auth, root.Config.ID) {
		bindings, err := mappingBindings(ctx, s.store, root, items)
		if err != nil {
			fail(w, r, "storage_failure")
			return
		}
		result := make(map[string]store.VideoBinding, len(bindings))
		for _, item := range items {
			if binding, ok := bindings[readObject(item)]; ok {
				result[item.Name] = binding
			}
		}
		reply["video_mappings"] = result
	}
	send(w, http.StatusOK, reply)
}

func (s *Server) statFile(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	r = r.WithContext(ctx)
	root, _, release, ok := s.authorizedRoot(w, r, "read")
	if !ok {
		return
	}
	defer release()
	name, ok := requestPath(w, r, true)
	if !ok {
		return
	}
	setCallStage(r, "stat")
	info, err := root.Stat(name)
	if err != nil {
		if files.Code(err) == "permission_denied" {
			setCallPermissionDeny(r, "service_account_fs", "check_service_account_acl")
		}
		fail(w, r, files.Code(err))
		return
	}
	send(w, http.StatusOK, info)
}

type authorizedFile struct {
	io.ReadSeeker
	valid func() bool
}

func (f authorizedFile) Read(p []byte) (int, error) {
	if !f.valid() {
		return 0, context.Canceled
	}
	return f.ReadSeeker.Read(p)
}

func (s *Server) readFile(w http.ResponseWriter, r *http.Request) {
	root, auth, release, ok := s.authorizedRoot(w, r, "read")
	if !ok {
		return
	}
	defer release()
	name, ok := requestPath(w, r, false)
	if !ok {
		return
	}
	setCallStage(r, "read")
	f, info, err := root.OpenRegular(name)
	if err != nil {
		if files.Code(err) == "permission_denied" {
			setCallPermissionDeny(r, "service_account_fs", "check_service_account_acl")
		}
		fail(w, r, files.Code(err))
		return
	}
	defer f.Close()
	if expected := r.URL.Query().Get("version"); expected != "" && expected != info.Version {
		fail(w, r, "precondition_failed")
		return
	}
	w.Header().Set("ETag", `"`+info.Version+`"`)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": info.Name}))
	http.ServeContent(w, r, info.Name, time.UnixMilli(info.ModifiedMS), authorizedFile{f, func() bool { return r.Context().Err() == nil && s.active(auth, root.Config.ID, "read") }})
}

func (s *Server) reload(w http.ResponseWriter, r *http.Request) {
	auth, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	if auth.principal.Kind != "administrator" {
		fail(w, r, "permission_denied")
		return
	}
	c, err := config.Load(s.configPath)
	if err != nil {
		fail(w, r, "invalid_request")
		return
	}
	current := s.baseConfig
	current.Principals = nil
	comparison := c
	comparison.Principals = nil
	if !reflect.DeepEqual(current, comparison) {
		fail(w, r, "restart_required")
		return
	}
	s.applicationMu.Lock()
	defer s.applicationMu.Unlock()
	managed, _, err := s.readApplicationRegistry(r.Context())
	if err != nil {
		fail(w, r, "storage_failure")
		return
	}
	principals, err := s.mergedApplicationPrincipals(c.Principals, managed)
	if err != nil {
		fail(w, r, "invalid_request")
		return
	}
	s.credentialBase = slices.Clone(c.Principals)
	s.setCredentials(principals)
	send(w, http.StatusOK, map[string]any{"reloaded": true})
}

func rootRevision(root *files.Root) string {
	if root == nil {
		return ""
	}
	return root.Revision
}
