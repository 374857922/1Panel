// Shared allowlist for Fleet shortcuts and node switching. Only existing
// parameter-free native routes backed by the Agent bridge belong here.
// Core-owned account, security and upgrade settings are intentionally excluded.
export const fleetNavigationGroups = [
    { label: '主机管理', entries: [
        { label: '服务器首页', route: 'home' },
        { label: '监控', route: 'Monitorx' },
        { label: '文件管理', route: 'File' },
        { label: '磁盘管理', route: 'Disk' },
        { label: '网络管理', route: 'NetworkManage' },
        { label: '进程管理', route: 'Process' },
        { label: '进程网络连接', route: 'ProcessNetwork' },
        { label: 'SSH 会话', route: 'SSHSession' },
        { label: 'SSH 管理', route: 'SSH' },
        { label: '防火墙', route: 'FirewallPort' },
    ] },
    { label: '容器与应用', entries: [
        { label: '容器', route: 'ContainerItem' },
        { label: 'Compose', route: 'Compose' },
        { label: '镜像', route: 'Image' },
        { label: '容器网络', route: 'Network' },
        { label: '存储卷', route: 'Volume' },
        { label: '镜像仓库', route: 'Repo' },
        { label: '应用商店', route: 'AppAll' },
        { label: '已安装应用', route: 'AppInstalled' },
    ] },
    { label: '网站与数据库', entries: [
        { label: '网站', route: 'Website' },
        { label: 'SSL 证书', route: 'SSL' },
        { label: 'PHP 运行环境', route: 'PHP' },
        { label: 'Node.js 运行环境', route: 'node' },
        { label: 'Java 运行环境', route: 'java' },
        { label: 'Go 运行环境', route: 'go' },
        { label: 'Python 运行环境', route: 'python' },
        { label: '.NET 运行环境', route: 'dotNet' },
        { label: 'MySQL', route: 'MySQL' },
        { label: 'PostgreSQL', route: 'PostgreSQL' },
        { label: 'Redis', route: 'Redis' },
        { label: 'MongoDB', route: 'MongoDB' },
    ] },
    { label: '日常运维', entries: [
        { label: '计划任务 / 定时备份', route: 'CronjobItem' },
        { label: '系统日志', route: 'HostSystemLog' },
        { label: 'SSH 登录日志', route: 'SSHLog' },
        { label: '任务日志', route: 'Task' },
    ] },
] as const;

export const fleetNativeRoutes = new Set<string>(fleetNavigationGroups.flatMap(group => group.entries.map(entry => entry.route)));
export function isFleetDestination(route: string, node: string): boolean {
    return fleetNativeRoutes.has(route) || (route === 'FleetManagement' && node === 'local');
}

// Reject stale selection data, identity mismatches, and unsupported nodes before changing UI context.
export function matchesFleetSelection(
    name: string, id: string,
    node: { id: string; name: string; state: string; connectivity: string },
    status: { nodeId: string; connectivity: string; health?: { capabilities?: string[] } },
): boolean {
    return node.id === id && node.name === name && node.state === 'approved' && node.connectivity === 'online' &&
        status.nodeId === id && status.connectivity === 'online' && !!status.health?.capabilities?.includes('panel-proxy');
}
