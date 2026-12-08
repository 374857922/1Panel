import http from '@/api';

export interface FleetNode {
    id: string;
    invitationId: string;
    name: string;
    displayName: string;
    endpoint: string;
    state: 'pending' | 'approved' | 'disabled' | 'revoked' | string;
    connectivity: 'online' | 'stale' | 'unreachable' | 'unconfigured' | 'unknown' | string;
    group: string;
    remark: string;
    csrFingerprint: string;
    createdAt: string;
    updatedAt: string;
    approvedBy?: string;
    approvedAt?: string;
    revokedBy?: string;
    revokedAt?: string;
    lastProbeAt?: string;
    lastSeenAt?: string;
    probeLatencyMs: number;
}

export interface FleetNodeQuery {
    after?: string;
    limit?: number;
    state?: string;
    group?: string;
    q?: string;
    connectivity?: string;
}

export interface FleetNodeSummary {
    total: number;
    pending: number;
    approved: number;
    disabled: number;
    revoked: number;
    online: number;
    stale: number;
    unreachable: number;
    unconfigured: number;
    unknown: number;
}

export interface FleetInvitation {
    id: string;
    name: string;
    endpoint: string;
    createdBy: string;
    createdAt: string;
    expiresAt: string;
    consumedAt?: string;
    revokedAt?: string;
}

export interface FleetCertificate {
    certificate: string;
    ca: string;
    controlPlaneId: string;
    fingerprint: string;
    notAfter: string;
    expired?: boolean;
}

export type FleetCertificateStatus = 'missing' | 'expired' | 'not_yet_valid' | 'expiring' | 'valid';
export type FleetCertificateFilter = FleetCertificateStatus | 'attention' | 'all';

export interface FleetCertificateInventoryItem {
    nodeId: string;
    name: string;
    displayName: string;
    endpoint: string;
    nodeState: 'approved' | 'disabled';
    status: FleetCertificateStatus;
    notAfter?: string;
}

export interface FleetCertificateInventoryPage {
    ca?: { status: string; notAfter?: string; fingerprint?: string };
    items: FleetCertificateInventoryItem[];
    nextAfter?: string;
}

export interface FleetPairing {
    controlPlaneId: string;
    nodeId: string;
    endpoint: string;
    ca: string;
    agentCertificate: string;
    coreCertificate: string;
    caFingerprint: string;
}

export interface FleetAuditEvent {
    id: number;
    actor: string;
    action: string;
    targetId: string;
    resourceType?: string;
    resourceId?: string;
    operationId?: string;
    outcome?: string;
    createdAt: string;
}

export interface FleetContainer {
    id: string;
    names: string[];
    image: string;
    state: string;
    status: string;
}
export type FleetAction = 'start' | 'stop' | 'restart';
export interface FleetOperation {
    id: string;
    nodeId: string;
    containerId: string;
    resourceType?: string;
    resourceId?: string;
    actor: string;
    action: string;
    state: string;
    createdAt: string;
    finishedAt?: string;
    totalBytes?: number;
    acknowledgedBytes?: number;
}
export interface FleetHealth {
    nodeId: string;
    connectivity: string;
    lastProbeAt?: string;
    lastSeenAt?: string;
    latencyMs: number;
    health?: {
        hostname: string;
        version?: string;
        buildRevision?: string;
        cpus: number;
        arch: string;
        os?: string;
        distribution?: string;
        distributionVersion?: string;
        distributionName?: string;
        environment?: {
            packageManagers: string[]; firewallTools: string[]; networkTools: string[];
            systemd: boolean; selinux: 'unknown' | 'enforcing' | 'permissive';
            dockerSocket: boolean; nativeAgentSocket: boolean;
        };
        capabilities?: string[];
        resources?: {
            cpuPercent?: number;
            memoryTotal: number;
            memoryAvailable: number;
            rootDiskTotal: number;
            rootDiskFree: number;
        };
    };
}

const prefix = '/core/fleet';
const cfg = { headers: { CurrentNode: 'local' }, errorMessageMode: 'manual' as const };
const nodePath = (id: string) => prefix + '/nodes/' + encodeURIComponent(id);

export const fleetSummary = () => http.get<FleetNodeSummary>(prefix + '/summary', {}, cfg);
export const fleetGroups = () => http.get<string[]>(prefix + '/groups', {}, cfg);
export const fleetNodes = (params: FleetNodeQuery = {}) =>
    http.get<FleetNode[]>(prefix + '/nodes', { limit: 50, ...params }, cfg);
export const fleetNodeDetail = (id: string) => http.get<FleetNode>(nodePath(id), {}, cfg);
export const fleetHealth = (id: string) => http.get<FleetHealth>(nodePath(id) + '/health', {}, cfg);
export const fleetCertificate = (id: string) => http.get<FleetCertificate>(nodePath(id) + '/certificate', {}, cfg);
export const fleetRotateCertificate = (id: string, previousFingerprint: string) =>
    http.postWithConfig<FleetPairing>(
        nodePath(id) + '/certificate/rotate',
        { previousFingerprint, confirm: true },
        cfg,
    );
export const fleetCommitCertificateRotation = (id: string, previousFingerprint: string) =>
    http.postWithConfig<{ fingerprint: string; state: string }>(nodePath(id) + '/certificate/rotate/commit', { previousFingerprint, confirm: true }, cfg);
export const fleetCertificateInventory = (status: FleetCertificateFilter, after?: string, limit = 50) =>
    http.get<FleetCertificateInventoryPage>(prefix + '/inventory/certificates', { status, after, limit }, cfg);
export const fleetRecentAudit = (before?: number, limit = 50) =>
    http.get<FleetAuditEvent[]>(prefix + '/audit', { order: 'desc', before, limit }, cfg);
export const fleetInvitations = (after = '') =>
    http.get<FleetInvitation[]>(prefix + '/enrollments', { limit: 50, after }, cfg);
export const fleetRevokeInvitation = (id: string) =>
    http.postWithConfig<void>(prefix + '/enrollments/' + encodeURIComponent(id) + '/revoke', {}, cfg);
export const fleetContainers = (id: string) => http.get<FleetContainer[]>(nodePath(id) + '/docker/containers', {}, cfg);
export const fleetOperations = (id: string) => http.get<FleetOperation[]>(nodePath(id) + '/operations', {}, cfg);
export const fleetDelete = (id: string) => http.delete<void>(nodePath(id), {}, cfg);
export const fleetPatch = (id: string, body: object) => http.patch<void>(nodePath(id), body, cfg);
export const fleetPost = <T>(id: string, action: string, body: object = {}) =>
    http.postWithConfig<T>(nodePath(id) + '/' + action, body, { ...cfg, timeout: 45000 });
export const fleetInvite = (name: string, endpoint: string) =>
    http.postWithConfig<{ invitation: FleetInvitation; token: string }>(
        prefix + '/enrollments',
        { name, endpoint, expiresInSeconds: 600 },
        cfg,
    );
export const fleetConsume = (token: string, csr: string) =>
    http.postWithConfig<FleetNode>(prefix + '/enrollments/consume', { token, csr }, cfg);

export interface FleetSSHEnrollRequest {
    resumeId?: string;
    compensateOnly?: boolean;
    name: string;
    endpoint: string;
    sshHost?: string;
    sshPort?: number;
    sshUser?: string;
    sshHostFingerprint: string;
    authMode: 'password' | 'key';
    sshPassword?: string;
    sshPrivateKey?: string;
    sshPassphrase?: string;
    group?: string;
    remark?: string;
}
export interface FleetSSHEnrollResult {
    node: FleetNode;
    probed: boolean;
    latencyMs: number;
    updaterConfigured?: boolean;
    transactionId?: string;
    phase?: string;
}
export interface FleetSSHEnrollmentTransaction {
    id: string; name: string; endpoint: string; sshHost: string; sshPort: number;
    fingerprint: string; nodeId?: string; fleetBinarySHA256?: string; phase: string; state: string; updatedAt: string;
}
export const fleetSSHTransactions = () => http.get<FleetSSHEnrollmentTransaction[]>(prefix + '/enrollments/ssh/transactions', { limit: 50 }, cfg);
export const fleetAbandonSSHTransaction = (id: string) => http.postWithConfig(prefix + '/enrollments/ssh/transactions/' + id + '/abandon', { confirm: true }, cfg);
export const fleetQuickEnrollSSH = (payload: FleetSSHEnrollRequest) =>
    http.postWithConfig<FleetSSHEnrollResult>(prefix + '/enrollments/ssh', payload, { ...cfg, timeout: 300000 });

export type FleetBatchAction = 'enable' | 'disable' | 'revoke' | 'group';
export interface FleetBatchResult {
    id: string;
    state: 'confirmed' | 'rejected' | 'unknown' | 'not_attempted';
    code?: string;
}
export interface FleetBatchOperationResult {
    nodeId: string;
    operationId?: string;
    taskId?: string;
    containerId?: string;
    state: 'confirmed' | 'rejected' | 'unknown' | 'not_attempted' | 'ready' | 'submitted' | 'started';
    code?: string;
}
export const fleetBatch = (ids: string[], action: FleetBatchAction, group?: string) =>
    http.postWithConfig<FleetBatchResult[]>(prefix + '/batch', { ids, action, ...(action === 'group' ? { group } : {}) }, { ...cfg, timeout: 45000 });

export interface FleetMetricSample {
    id: number;
    nodeId: string;
    observedAt: string;
    cpuPercent?: number;
    memoryPercent?: number;
    memoryTotal: number;
    memoryAvailable: number;
    rootDiskPercent?: number;
    rootDiskTotal: number;
    rootDiskFree: number;
    load1?: number;
    load5?: number;
    load15?: number;
    networkBytesSent: number;
    networkBytesRecv: number;
}
export interface FleetInventoryContainer {
    nodeId: string;
    nodeName: string;
    container: FleetContainer;
}
export interface FleetContainerInventory {
    nodes: Array<{ nodeId: string; name: string; state: string; containers: number; code?: string }>;
    containers: FleetInventoryContainer[];
    nextAfter?: string;
}
export type FleetNativeAction = 'compose.create' | 'compose.deploy' | 'compose.operate' | 'compose.update' | 'app.install' | 'app.operate' | 'backup.create' | 'backup.restore' | 'backup.schedule';
export const fleetMetrics = (id: string, limit = 500) =>
    http.get<FleetMetricSample[]>(nodePath(id) + '/metrics', { limit }, cfg);
export const fleetContainerInventory = (after = '', limit = 50) =>
    http.get<FleetContainerInventory>(prefix + '/inventory/containers', { after, limit }, cfg);
export const fleetBatchDockerAction = (
    targets: Array<{ nodeId: string; containerId: string }>,
    action: FleetAction,
    dryRun = false,
) => http.postWithConfig<FleetBatchOperationResult[]>(prefix + '/batch/docker/action', { targets, action, dryRun }, { ...cfg, timeout: 1800000 });
export const fleetBatchNative = (
    action: FleetNativeAction,
    targets: Array<{ nodeId: string; body: object }>,
    dryRun = false,
    confirm = false,
) => http.postWithConfig<FleetBatchOperationResult[]>(
    prefix + '/batch/native',
    { action, targets, dryRun, confirm },
    { ...cfg, timeout: 1800000 },
);
export const fleetTransferFile = (request: {
    sourceNodeId: string;
    destinationNodeId: string;
    sourcePath: string;
    destinationDir: string;
    overwrite: boolean;
    confirm: boolean;
    dryRun: boolean;
    background?: boolean;
}) => http.postWithConfig<{
    state: string;
    jobId?: string;
    sourceOperationId?: string;
    destinationOperationId?: string;
    fileName?: string;
    size?: number;
    sha256?: string;
    destinationExists?: boolean;
}>(prefix + '/transfer/file', request, { ...cfg, timeout: 1800000 });

export const fleetBatchAgentUpgrade = (
    artifact: File,
    version: string,
    signature: string,
    targets: string[],
    dryRun = true,
    confirm = false,
) => {
    const form = new FormData();
    form.append('artifact', artifact, artifact.name);
    form.append('version', version);
    form.append('signature', signature);
    form.append('targets', JSON.stringify(targets));
    form.append('dryRun', String(dryRun));
    form.append('confirm', String(confirm));
    return http.postWithConfig<FleetBatchOperationResult[]>(
        prefix + '/batch/agent/upgrade',
        form,
        { ...cfg, timeout: 5400000 },
    );
};

export const fleetReconcileNativeTask = (id: string, operation: string) => http.postWithConfig<FleetBatchOperationResult>(nodePath(id) + '/operations/' + encodeURIComponent(operation) + '/reconcile', {}, { ...cfg, timeout: 45000 });

export interface FleetResourceNode {
    nodeId: string; name: string; group: string; connectivity: string; lastSeenAt?: string;
    latencyMs: number; cpus?: number; arch?: string; os?: string; distribution?: string; distributionVersion?: string; distributionName?: string;
    resources?: { cpuPercent?: number; memoryPercent?: number; rootDiskPercent?: number; memoryTotal: number; memoryAvailable: number; rootDiskTotal: number; rootDiskFree: number };
}
export interface FleetResourceInventory { nodes: FleetResourceNode[]; nextAfter?: string }
export const fleetResourceInventory = (after = '', group = '') => http.get<FleetResourceInventory>(prefix + '/inventory/resources', { after, group, limit: 50 }, cfg);

export interface FleetOperationRow extends FleetOperation {
    nodeName: string;
    nodeDisplayName: string;
}
export const fleetOperationPage = (params: { nodeId?: string; state?: string; resourceType?: string; before?: string; limit?: number } = {}) =>
    http.get<{ items: FleetOperationRow[]; nextBefore?: string }>(prefix + '/operations', { limit: 50, ...params }, cfg);

export interface FleetAppSummary { id: number; name: string; appKey: string; appName: string; version: string; status: string; httpPort: number; ready: number; total: number }
export interface FleetAppNode { nodeId: string; name: string; state: string; code?: string; total: number; apps: FleetAppSummary[] }
export const fleetAppInventory = (params: { after?: string; group?: string; page?: number; q?: string }) =>
    http.get<{ nodes: FleetAppNode[]; nextAfter?: string; page: number; pageSize: number }>(prefix + '/inventory/apps', { limit: 8, ...params }, { ...cfg, timeout: 50000 });

export interface FleetMetricBucket { epoch: number; samples: number; cpuPercent: number | null; memoryPercent: number | null; rootDiskPercent: number | null }
export interface FleetMetricSeries { from: number; to: number; step: number; nodes: Array<{nodeId:string;name:string;buckets:FleetMetricBucket[]}> }
export const fleetMetricSeries = (ids: string[], hours: number) => http.get<FleetMetricSeries>(prefix + '/inventory/metrics', { nodes: ids.join(','), hours }, cfg);

export const fleetHealthAlerts = (before?: number, limit = 50) => http.get<FleetAuditEvent[]>(prefix + '/health/alerts', { before, limit }, cfg);

export const fleetCancelFileJob = (id: string) => http.postWithConfig<void>(prefix + '/transfer/file/jobs/' + encodeURIComponent(id) + '/cancel', {}, cfg);

export const fleetResumeFileJob = (id: string) => http.postWithConfig<void>(prefix + '/transfer/file/jobs/' + encodeURIComponent(id) + '/resume', {}, cfg);
export const fleetFileJob = (id: string) => http.get<{ id: string; state: string; overwrite: boolean; size: number; sourcePath: string; destinationDir: string; sha256?: string }>(prefix + '/transfer/file/jobs/' + encodeURIComponent(id), {}, cfg);

export interface FleetBackupPolicy {
    id: number; name: string; type: string; spec: string; status: string; retainCopies: number;
    retryTimes: number; timeout: number; sourceAccounts?: string[]; lastRecordStatus: string; lastRecordTime: string;
}
export interface FleetBackupNode {
    nodeId: string; name: string; displayName: string; state: string; code?: string; nativeTotal: number; policies: FleetBackupPolicy[];
}
export interface FleetBackupRun { id: number; cronjobID: number; startTime: string; status: string; interval: number }
export const fleetBackupInventory = (params: { nodeId?: string; group?: string; after?: string; q?: string; page?: number }) =>
    http.get<{ nodes: FleetBackupNode[]; nextAfter?: string; page: number; pageSize: number }>(prefix + '/inventory/backups', { limit: 8, ...params }, { ...cfg, timeout: 50000 });
export const fleetBackupRuns = (nodeId: string, policy: FleetBackupPolicy, page: number, days: number) =>
    http.get<{ items: FleetBackupRun[]; total: number }>(nodePath(nodeId) + '/backups/policies/' + encodeURIComponent(String(policy.id)) + '/runs',
        { name: policy.name, type: policy.type, page, days }, { ...cfg, timeout: 30000 });
export const fleetBackupPolicyStatus = (
    nodeId: string,
    policy: FleetBackupPolicy,
    status: 'Enable' | 'Disable',
) =>
    http.postWithConfig<{ operationId: string; state: string }>(
        nodePath(nodeId) + '/backups/policies/' + encodeURIComponent(String(policy.id)) + '/status',
        { name: policy.name, type: policy.type, status },
        { ...cfg, timeout: 45000 },
    );
export const fleetBackupPolicyUpdate = (
    nodeId: string,
    policy: FleetBackupPolicy,
    patch: { spec: string; retainCopies: number; retryTimes: number; timeout: number },
) =>
    http.postWithConfig<{ operationId: string; state: string }>(
        nodePath(nodeId) + '/backups/policies/' + encodeURIComponent(String(policy.id)) + '/update',
        { name: policy.name, type: policy.type, ...patch },
        { ...cfg, timeout: 45000 },
    );
export const fleetBackupPolicyDelete = (
    nodeId: string,
    policy: FleetBackupPolicy,
    options: { cleanData: boolean; cleanRemoteData: boolean; confirm: boolean },
) =>
    http.postWithConfig<{ operationId: string; state: string }>(
        nodePath(nodeId) + '/backups/policies/' + encodeURIComponent(String(policy.id)) + '/delete',
        { name: policy.name, type: policy.type, ...options },
        { ...cfg, timeout: 45000 },
    );

export interface FleetImagePlatformReport {
    nodeId: string; state: string; code?: string;
    report?: {engineOS: string; engineArch: string; images: {image:string;state:string;os?:string;arch?:string;variant?:string;id?:string}[]};
}
export const fleetImagePlatformCheck = (targets: string[], images: string[]) =>
    http.postWithConfig<FleetImagePlatformReport[]>(prefix + '/batch/docker/platform', {targets,images}, {...cfg,timeout:190000});

export const fleetGuardedFirewallUpdate = (
    nodeId: string,
    payload: { instanceKey: string; scope: object; rule: object; confirm: boolean },
) =>
    http.postWithConfig<{ operationId: string; state: string }>(
        nodePath(nodeId) + '/firewall/rule',
        payload,
        { ...cfg, timeout: 190000 },
    );

export interface FleetCARollout {
    id: string; controlPlaneId: string; oldFingerprint: string; newFingerprint: string;
    state: string; endsAt: string; createdAt: string;
}
export interface FleetCARolloutNode {
    rolloutId: string; nodeId: string; name: string; endpoint: string; oldFingerprint: string;
    candidateFingerprint?: string; state: string; verifiedAt?: string;
}
export interface FleetCARolloutReadiness {
    snapshot: number; verified: number; blocked: number; changed: number; untracked: number;
    stale: number; preparationReady: boolean; retirementAllowed: boolean;
}
const caRolloutPath = (id: string) => prefix + '/ca/rollouts/' + encodeURIComponent(id);
export const fleetCARollouts = () => http.get<FleetCARollout[]>(prefix + '/ca/rollouts', { limit: 100 }, cfg);
export const fleetBeginCARollout = (oldFingerprint: string, newFingerprint: string, transition: Record<string, unknown>) =>
    http.postWithConfig<FleetCARollout>(prefix + '/ca/rollouts', { confirm: true, oldFingerprint, newFingerprint, transition }, cfg);
export const fleetCARolloutNodes = (id: string, after?: string) =>
    http.get<FleetCARolloutNode[]>(caRolloutPath(id) + '/nodes', { limit: 100, after }, cfg);
export const fleetCARolloutReadiness = (id: string) =>
    http.get<FleetCARolloutReadiness>(caRolloutPath(id) + '/readiness', {}, cfg);
export const fleetCancelCARollout = (id: string) =>
    http.postWithConfig(caRolloutPath(id) + '/cancel', { confirm: true }, cfg);
export const fleetStageCARollout = (id: string, nodeId: string) =>
    http.postWithConfig<{ transition: Record<string, unknown>; pairing: FleetPairing }>(caRolloutPath(id) + '/nodes/' + encodeURIComponent(nodeId) + '/stage', { confirm: true }, cfg);
export const fleetProbeCARollout = (id: string, nodeId: string) =>
    http.postWithConfig(caRolloutPath(id) + '/nodes/' + encodeURIComponent(nodeId) + '/probe', { confirm: true }, cfg);

export interface FleetScheduledTarget { nodeId: string; containerId?: string; body?: Record<string, unknown>; after?: number[] }
export interface FleetScheduledTask {
    id: string; batchId: string; nodeId: string; containerId?: string; action: string; dependsOn?: string; priority?: number;
    actor: string; state: string; attempts: number; runAt: string; deadline: string;
    code?: string; phase?: string; totalBytes?: number; acknowledgedBytes?: number; acknowledged: boolean; createdAt: string; finishedAt?: string;
}
export interface FleetScheduledRequest {
    requestId: string; action: string; targets: FleetScheduledTarget[]; runAt?: string; confirm?: boolean; sequential?: boolean; priority?: number;
}
export const fleetEnqueueTasks = (request: FleetScheduledRequest) =>
    http.postWithConfig<FleetScheduledTask[]>(prefix + '/tasks', request, cfg);
export const fleetScheduledTasks = (state = '', before = '') =>
    http.get<FleetScheduledTask[]>(prefix + '/tasks', { state, before, limit: 100 }, cfg);
export const fleetCancelTask = (id: string) => http.postWithConfig(prefix + '/tasks/' + encodeURIComponent(id) + '/cancel', {}, cfg);
export const fleetAcknowledgeTask = (id: string) => http.postWithConfig(prefix + '/tasks/' + encodeURIComponent(id) + '/acknowledge', { confirm: true }, cfg);

export interface FleetScheduledPolicy {
    id: string; actor: string; action: string; targetCount: number;
    intervalSeconds: number; cron?: string; state: string; nextAt: string; lastBatchId?: string; lastCode?: string;
}
export const fleetCreateTaskPolicy = (request: FleetScheduledRequest & { intervalSeconds?: number; cron?: string }) =>
    http.postWithConfig<FleetScheduledPolicy>(prefix + '/task-policies', request, cfg);
export const fleetTaskPolicies = (before = '') =>
    http.get<FleetScheduledPolicy[]>(prefix + '/task-policies', { before, limit: 100 }, cfg);
export const fleetStopTaskPolicy = (id: string) =>
    http.postWithConfig(prefix + '/task-policies/' + encodeURIComponent(id) + '/stop', { confirm: true }, cfg);

export interface FleetReleaseManifest {
    schema: number; repository: string; version: string; revision: string; channel: string;
    createdAt: string; archive: string; sha256: string; size: number;
    agents: { arch: string; sha256: string; size: number; signature: string }[];
}
export interface FleetReleaseStatus {
    offline: boolean; configured: boolean; cacheReady: boolean; updaterReady?: boolean; currentVersion: string; revision: string;
    installedVersion?: string; updaterGenerationState?: string; updaterGenerationVersion?: string;
    arch: string; releases: FleetReleaseManifest[];
}
export interface FleetOnlineRelease { version: string; channel: string; publishedAt: string; notes: string; signedManifestAvailable: boolean; newer?: boolean }
export const fleetReleaseStatus = () => http.get<FleetReleaseStatus>(prefix + '/releases', {}, cfg);
export const fleetOnlineReleases = () => http.get<FleetOnlineRelease[]>(prefix + '/releases/online', {}, { ...cfg, timeout: 15000 });
export const fleetUploadRelease = (manifest: File, archive: File) => {
    const form = new FormData(); form.append('manifest', manifest); form.append('archive', archive);
    return http.postWithConfig<FleetReleaseManifest>(prefix + '/releases/upload', form, { ...cfg, timeout: 1200000 });
};
export const fleetDownloadRelease = (version: string) =>
    http.postWithConfig<FleetReleaseManifest>(prefix + '/releases/download', { version }, { ...cfg, timeout: 1200000 });
export const fleetCachedAgentUpgrade = (digest: string, arch: string, targets: string[], dryRun: boolean) =>
    http.postWithConfig<FleetBatchOperationResult[]>(prefix + '/releases/' + encodeURIComponent(digest) + '/agent-upgrade',
        { arch, targets, dryRun, confirm: !dryRun }, { ...cfg, timeout: 5400000 });

export const fleetDistributeRelease = (digest: string, targets: string[]) =>
    http.postWithConfig<FleetBatchOperationResult[]>(prefix + '/releases/' + encodeURIComponent(digest) + '/distribute',
        { targets, confirm: true }, { ...cfg, timeout: 5400000 });

export const fleetQueueReleaseDistribution = (digest: string, requestId: string, targets: string[]) =>
    http.postWithConfig<{ batchId: string; version: string; tasks: FleetScheduledTask[] }>(prefix + '/releases/' + encodeURIComponent(digest) + '/queue-distribution',
        { requestId, targets, confirm: true }, { ...cfg, timeout: 60000 });

export interface FleetUpgradeJob { id: string; digest: string; state: string; code?: string; version?: string; revision?: string; createdAt: number; updatedAt: number }
export const fleetQueueReleaseInstall = (digest: string, requestId: string, targets: string[], distributeFirst?: boolean) =>
    http.postWithConfig<{ batchId: string; version: string; tasks: FleetScheduledTask[] }>(prefix + '/releases/' + encodeURIComponent(digest) + '/queue-install',
        { requestId, targets, confirm: true, distributeFirst }, { ...cfg, timeout: 60000 });
export const fleetQueueLocalUpgrade = (digest: string, id: string) =>
    http.postWithConfig<FleetUpgradeJob>(prefix + '/releases/' + encodeURIComponent(digest) + '/local-install',
        { digest, id, confirm: true }, { ...cfg, timeout: 60000 });
export const fleetLocalUpgradeJobs = () => http.get<FleetUpgradeJob[]>(prefix + '/releases/local-jobs', {}, cfg);

export interface FleetReleaseTransfer { digest: string; size: number; offset: number; complete: boolean }
export const fleetBeginReleaseUpload = (manifest: string, size: number) =>
    http.postWithConfig<FleetReleaseTransfer>(prefix + '/releases/resume', { manifest, size }, { ...cfg, timeout: 120000 });
export const fleetUploadReleaseChunk = (digest: string, offset: number, data: Blob, hash: string) =>
    http.postWithConfig<FleetReleaseTransfer>(prefix + '/releases/resume/' + encodeURIComponent(digest) + '/chunk/' + offset, data,
        { ...cfg, timeout: 120000, headers: { ...cfg.headers, 'Content-Type': 'application/octet-stream', 'X-Fleet-Chunk-SHA256': hash } });
export const fleetFinishReleaseUpload = (digest: string) =>
    http.postWithConfig<FleetReleaseTransfer>(prefix + '/releases/resume/' + encodeURIComponent(digest) + '/finish', { confirm: true }, { ...cfg, timeout: 120000 });
export const fleetDiscardReleaseUpload = (digest: string) =>
    http.postWithConfig(prefix + '/releases/resume/' + encodeURIComponent(digest) + '/discard', { confirm: true }, cfg);

export interface FleetReleasePartial { digest: string; version: string; size: number; offset: number; busy: boolean }
export const fleetReleasePartials = () => http.get<FleetReleasePartial[]>(prefix + '/releases/partials', {}, cfg);

export interface FleetReleaseRetention { manifest: FleetReleaseManifest; protected: boolean; reason: string }
export const fleetReleaseRetention = () => http.get<FleetReleaseRetention[]>(prefix + '/releases/retention', {}, cfg);
export const fleetRetireRelease = (digest: string) => http.postWithConfig(prefix + '/releases/' + encodeURIComponent(digest) + '/retire', { confirm: true }, cfg);

export interface FleetReleaseEvent { id: number; actor: string; action: string; targetId: string; operationId: string; outcome?: string; createdAt: string }
export const fleetReleaseTaskEvents = (id: string, before = 0) =>
    http.get<FleetReleaseEvent[]>(prefix + '/tasks/' + encodeURIComponent(id) + '/release-events', { before, limit: 100 }, cfg);

export interface FleetLocalUpgradeEvent { state: string; code: string; at: number }
export const fleetLocalUpgradeEvents = (id: string) => http.get<FleetLocalUpgradeEvent[]>(prefix + '/releases/local-jobs/' + encodeURIComponent(id) + '/events', {}, cfg);

export const fleetReleaseAlerts = () => http.get<FleetScheduledTask[]>(prefix + '/releases/alerts', { limit: 50 }, cfg);
