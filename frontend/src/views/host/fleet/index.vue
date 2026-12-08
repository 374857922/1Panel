<template>
    <section class="fleet-page" v-loading="busy">
        <div class="page-header">
            <div class="page-title">
                <h2>多服务器管理</h2>
                <p>统一注册、分组、监控和管理已接入的 1Panel 服务器</p>
            </div>
            <div class="header-actions">
                <el-button v-if="currentNode !== 'local'" :disabled="busy" @click="returnToCore">返回主控</el-button>
                <el-switch v-model="autoRefresh" inline-prompt active-text="自动刷新" inactive-text="手动" />
                <el-button :disabled="busy" @click="refreshAllAction">刷新</el-button>
                <el-dropdown :disabled="busy" @command="handleCenterCommand">
                    <el-button :disabled="busy">集群中心</el-button>
                    <template #dropdown>
                        <el-dropdown-menu>
                            <el-dropdown-item command="app">统一应用管理</el-dropdown-item>
                            <el-dropdown-item command="backup">统一备份管理</el-dropdown-item>
                            <el-dropdown-item command="metric">集群历史监控</el-dropdown-item>
                            <el-dropdown-item command="operation">运维任务中心</el-dropdown-item>
                            <el-dropdown-item divided command="cert">{{ t('fleetDialogs.certificateInventory') }}</el-dropdown-item>
                            <el-dropdown-item command="audit">{{ t('fleetDialogs.audit') }}</el-dropdown-item>
                        </el-dropdown-menu>
                    </template>
                </el-dropdown>
                <el-dropdown :disabled="busy" @command="handleOpsCommand">
                    <el-button :disabled="busy">批量运维</el-button>
                    <template #dropdown>
                        <el-dropdown-menu>
                            <el-dropdown-item command="native" :disabled="!selectedRows.some(row => row.state === 'approved')">多节点批量运维</el-dropdown-item>
                            <el-dropdown-item command="upgrade" :disabled="!selectedRows.some(row => row.state === 'approved')">Agent 滚动升级</el-dropdown-item>
                            <el-dropdown-item command="image" :disabled="!selectedRows.some(row => row.state === 'approved')">镜像架构检查</el-dropdown-item>
                            <el-dropdown-item divided command="transfer" :disabled="transferNodes.length < 2">跨节点文件传输</el-dropdown-item>
                        </el-dropdown-menu>
                    </template>
                </el-dropdown>
                <el-button type="primary" :disabled="busy" @click="openEnrollment">注册服务器</el-button>
            </div>
        </div>

        <el-alert v-if="error" :title="error" type="error" :closable="true" show-icon @close="error = ''" />
        <el-alert v-if="notice" :title="notice" type="success" :closable="true" show-icon @close="notice = ''" />

        <div class="summary-grid">
            <el-card shadow="hover" class="summary-card">
                <el-statistic title="服务器总数" :value="summary.total" />
                <span class="summary-hint">已登记的全部节点</span>
            </el-card>
            <el-card shadow="hover" class="summary-card">
                <el-statistic title="在线" :value="summary.online" />
                <span class="summary-hint success-text">最近 3 分钟探测正常</span>
            </el-card>
            <el-card shadow="hover" class="summary-card">
                <el-statistic title="待审批" :value="summary.pending" />
                <span class="summary-hint warning-text">等待管理员核验</span>
            </el-card>
            <el-card shadow="hover" class="summary-card">
                <el-statistic title="连接异常" :value="summary.stale + summary.unreachable + summary.unconfigured + summary.unknown" />
                <span class="summary-hint">过期、不可达或未配置</span>
            </el-card>
            <el-card shadow="hover" class="summary-card">
                <el-statistic title="已禁用" :value="summary.disabled" />
                <span class="summary-hint">不会接受新的远程操作</span>
            </el-card>
            <el-card shadow="hover" class="summary-card">
                <el-statistic title="已吊销" :value="summary.revoked" />
                <span class="summary-hint danger-text">终态节点</span>
            </el-card>
        </div>

        <el-card class="section-card tabs-card">
            <el-tabs v-model="activeMainTab" class="fleet-main-tabs">
                <el-tab-pane :label="`服务器节点 · 管理入口（${summary.total}）`" name="nodes">
                    <div class="tab-toolbar">
                        <div class="filter-bar compact-bar">
                            <el-input
                                v-model="filters.q"
                                :disabled="busy"
                                clearable
                                class="search-input"
                                placeholder="搜索名称、地址或备注"
                                @keyup.enter="applyFilters"
                                @clear="applyFilters"
                            />
                            <el-select v-model="filters.state" :disabled="busy" clearable placeholder="全部管理状态" class="filter-select" @change="applyFilters">
                                <el-option label="待审批" value="pending" />
                                <el-option label="已启用" value="approved" />
                                <el-option label="已禁用" value="disabled" />
                                <el-option label="已吊销" value="revoked" />
                            </el-select>
                            <el-select v-model="filters.connectivity" :disabled="busy" clearable placeholder="全部连接状态" class="filter-select" @change="applyFilters">
                                <el-option label="在线" value="online" />
                                <el-option label="连接过期" value="stale" />
                                <el-option label="不可达" value="unreachable" />
                                <el-option label="未配置凭据" value="unconfigured" />
                                <el-option label="未知" value="unknown" />
                            </el-select>
                            <el-select v-model="filters.group" :disabled="busy" clearable filterable placeholder="全部分组" class="filter-select" @change="applyFilters">
                                <el-option v-for="group in groups" :key="group" :label="group" :value="group" />
                            </el-select>
                            <el-button type="primary" :disabled="busy" @click="applyFilters">查询</el-button>
                            <el-button :disabled="busy" @click="resetFilters">重置</el-button>
                        </div>
                        <div class="header-actions">
                            <el-button size="small" :disabled="busy || !selectedRows.some(row => row.state === 'approved')" @click="probeSelected">
                                探测已启用节点
                            </el-button>
                            <el-button size="small" :disabled="busy" @click="toggleInvitations">
                                {{ showInvitations ? '收起邀请记录' : '邀请记录' }}
                            </el-button>
                        </div>
                    </div>

                    <div class="batch-toolbar">
                        <span class="muted">本页已选 <strong>{{ selectedRows.length }}</strong> 台</span>
                        <div class="batch-actions">
                            <el-button size="small" :disabled="busy || !selectedRows.some(row => row.state === 'disabled')" @click="openBatch('enable')">批量启用</el-button>
                            <el-button size="small" :disabled="busy || !selectedRows.some(row => row.state === 'approved')" @click="openBatch('disable')">批量禁用</el-button>
                            <el-button size="small" :disabled="busy || !selectedRows.some(row => row.state !== 'revoked')" @click="openBatch('group')">批量分组</el-button>
                            <el-button size="small" type="danger" plain :disabled="busy || !selectedRows.some(row => row.state !== 'revoked')" @click="openBatch('revoke')">批量吊销</el-button>
                        </div>
                    </div>

                    <el-table
                        ref="nodeTable"
                        :data="nodes"
                        row-key="id"
                        highlight-current-row
                        empty-text="暂无服务器，点击右上角注册服务器"
                        @selection-change="selectionChanged"
                        @row-dblclick="openDetail"
                    >
                        <el-table-column type="selection" width="44" />
                        <el-table-column label="服务器" min-width="180">
                            <template #default="{ row }">
                                <div class="node-cell">
                                    <div class="node-cell-main">
                                        <el-button link type="primary" class="node-title" @click="openDetail(row)">{{ row.displayName || row.name }}</el-button>
                                        <el-tag v-if="currentNode === row.name" size="small" type="success">当前节点</el-tag>
                                    </div>
                                    <small class="muted">{{ row.name }}</small>
                                </div>
                            </template>
                        </el-table-column>
                        <el-table-column label="内网地址" min-width="210">
                            <template #default="{ row }"><span class="break-text">{{ row.endpoint }}</span></template>
                        </el-table-column>
                        <el-table-column label="分组" min-width="110">
                            <template #default="{ row }">{{ row.group || '未分组' }}</template>
                        </el-table-column>
                        <el-table-column label="管理状态" width="105">
                            <template #default="{ row }">
                                <el-tag :type="stateTagType(row.state)" effect="light">{{ stateLabel(row.state) }}</el-tag>
                            </template>
                        </el-table-column>
                        <el-table-column label="连接状态" width="115">
                            <template #default="{ row }">
                                <el-tag :type="connectivityTagType(row.connectivity)" effect="light">{{ connectivityLabel(row.connectivity) }}</el-tag>
                            </template>
                        </el-table-column>
                        <el-table-column label="延迟" width="85">
                            <template #default="{ row }">{{ row.connectivity === 'online' ? row.probeLatencyMs + ' ms' : '—' }}</template>
                        </el-table-column>
                        <el-table-column label="最后在线" min-width="165">
                            <template #default="{ row }">{{ formatTime(row.lastSeenAt) }}</template>
                        </el-table-column>
                        <el-table-column label="操作" fixed="right" width="235">
                            <template #default="{ row }">
                                <div class="table-actions">
                                    <el-button link type="primary" :disabled="busy || row.state !== 'approved' || row.connectivity !== 'online'" @click="openNative(row, 'home')">管理</el-button>
                                    <el-dropdown :disabled="busy || row.state !== 'approved' || row.connectivity !== 'online'" @command="route => openNative(row, String(route))">
                                        <el-button link type="primary" :disabled="busy || row.state !== 'approved' || row.connectivity !== 'online'">快捷入口</el-button>
                                        <template #dropdown>
                                            <el-dropdown-menu>
                                                <template v-for="group in fleetNavigationGroups" :key="group.label">
                                                    <el-dropdown-item disabled divided>{{ group.label }}</el-dropdown-item>
                                                    <el-dropdown-item v-for="entry in group.entries" :key="entry.route" :command="entry.route">{{ entry.label }}</el-dropdown-item>
                                                </template>
                                            </el-dropdown-menu>
                                        </template>
                                    </el-dropdown>
                                    <el-button link type="primary" :disabled="busy" @click="openDetail(row)">详情</el-button>
                                    <el-button link :disabled="busy || row.state === 'revoked'" @click="editNode(row)">编辑</el-button>
                                </div>
                            </template>
                        </el-table-column>
                    </el-table>

                    <div class="table-footer">
                        <span class="muted">每页 {{ pageSize }} 条 · 当前第 {{ pageIndex + 1 }} 页</span>
                        <div class="header-actions">
                            <el-button size="small" :disabled="busy || pageIndex === 0" @click="previousPage">上一页</el-button>
                            <el-button size="small" :disabled="busy || !hasNextPage" @click="nextPage">下一页</el-button>
                        </div>
                    </div>
                </el-tab-pane>

                <el-tab-pane :label="`服务器资源总览（${resourceNodes.length}）`" name="resources">
                    <div class="tab-toolbar">
                        <span class="muted">汇总已加载在线节点的 CPU、内存与根分区容量</span>
                        <div class="header-actions">
                            <el-select v-model="resourceGroup" size="small" clearable placeholder="全部分组" class="filter-select" :disabled="busy" @change="refreshResources">
                                <el-option v-for="group in groups" :key="group" :label="group" :value="group" />
                            </el-select>
                            <el-button size="small" :disabled="busy" @click="refreshResources">刷新</el-button>
                            <el-button v-if="resourceAfter" size="small" :disabled="busy" @click="moreResources">加载更多</el-button>
                        </div>
                    </div>
                    <div class="resource-summary-grid">
                        <div class="resource-stat-box">
                            <el-statistic title="已加载在线 CPU 核数" :value="resourceTotals.cpus" />
                        </div>
                        <div class="resource-stat-box">
                            <el-statistic title="在线内存容量（GiB）" :value="resourceTotals.memory / 1073741824" :precision="1" />
                        </div>
                        <div class="resource-stat-box">
                            <el-statistic title="在线根分区容量（GiB）" :value="resourceTotals.disk / 1073741824" :precision="1" />
                        </div>
                        <div class="resource-stat-box">
                            <el-statistic title="有资源样本的节点" :value="resourceTotals.samples" />
                        </div>
                    </div>
                    <el-table :data="resourceNodes" row-key="nodeId" empty-text="暂无已加载的节点资源样本">
                        <el-table-column prop="name" label="节点" min-width="140" />
                        <el-table-column label="分组" min-width="100">
                            <template #default="{ row }">{{ row.group || '未分组' }}</template>
                        </el-table-column>
                        <el-table-column label="连接" width="110">
                            <template #default="{ row }">
                                <el-tag :type="connectivityTagType(row.connectivity)" effect="light">{{ connectivityLabel(row.connectivity) }}</el-tag>
                            </template>
                        </el-table-column>
                        <el-table-column label="平台" min-width="190" show-overflow-tooltip>
                            <template #default="{row}">{{ row.distributionName || [row.distribution, row.distributionVersion].filter(Boolean).join(' ') || row.os || '—' }} · {{ row.arch || '—' }}</template>
                        </el-table-column>
                        <el-table-column label="CPU" min-width="110">
                            <template #default="{ row }">{{ row.resources?.cpuPercent == null ? '—' : row.resources.cpuPercent.toFixed(1) + '%' }}</template>
                        </el-table-column>
                        <el-table-column label="内存" min-width="160">
                            <template #default="{ row }">{{ row.resources ? formatBytes(row.resources.memoryTotal - row.resources.memoryAvailable) + ' / ' + formatBytes(row.resources.memoryTotal) : '—' }}</template>
                        </el-table-column>
                        <el-table-column label="根分区" min-width="160">
                            <template #default="{ row }">{{ row.resources ? formatBytes(row.resources.rootDiskTotal - row.resources.rootDiskFree) + ' / ' + formatBytes(row.resources.rootDiskTotal) : '—' }}</template>
                        </el-table-column>
                        <el-table-column label="上次成功采样" min-width="175">
                            <template #default="{ row }">{{ formatTime(row.lastSeenAt) }}</template>
                        </el-table-column>
                    </el-table>
                    <div class="helper-text">仅统计已加载的在线节点；离线、过期或没有指标的节点不参与容量汇总。根分区不是全盘容量。</div>
                </el-tab-pane>

                <el-tab-pane :label="`跨节点容器总览（${fleetInventory.containers.length}）`" name="containers">
                    <div class="tab-toolbar">
                        <span class="muted">按节点采集 Docker 容器列表并支持批量启停/重启</span>
                        <div class="header-actions">
                            <el-button size="small" type="primary" :disabled="busy" @click="refreshFleetInventory">刷新容器</el-button>
                            <el-button v-if="containerInventoryNextAfter" size="small" :disabled="busy" @click="loadMoreFleetInventory">下一页节点</el-button>
                        </div>
                    </div>
                    <el-table :data="fleetInventory.nodes" row-key="nodeId" empty-text="点击「刷新容器」读取已启用节点的 Docker 容器" class="sub-table">
                        <el-table-column prop="name" label="服务器" min-width="160" />
                        <el-table-column prop="state" label="采集状态" width="110" />
                        <el-table-column prop="containers" label="容器数" width="90" />
                        <el-table-column prop="code" label="说明" min-width="160" />
                    </el-table>
                    <div class="batch-toolbar">
                        <span class="muted">已选择 <strong>{{ chosenContainers.length }}</strong> 个容器（最多 50 个）</span>
                        <div class="batch-actions">
                            <el-button size="small" v-for="action in containerActions" :key="action" :disabled="busy || !chosenContainers.length || chosenContainers.length > 50" @click="batchSelectedContainers(action)">{{ action }}</el-button>
                        </div>
                    </div>
                    <el-table v-if="dockerBatchResults.length" :data="dockerBatchResults" :row-key="row => row.nodeId + ':' + row.containerId" class="sub-table">
                        <el-table-column prop="nodeId" label="节点 ID" min-width="160" />
                        <el-table-column prop="containerId" label="容器 ID" min-width="180" show-overflow-tooltip />
                        <el-table-column prop="state" label="执行结果" />
                        <el-table-column prop="code" label="结果代码" />
                    </el-table>
                    <el-table :data="fleetInventory.containers" :row-key="containerRowKey" @selection-change="onContainerSelection" empty-text="当前节点页没有可展示的容器">
                        <el-table-column type="selection" width="45" />
                        <el-table-column prop="nodeName" label="服务器" min-width="130" />
                        <el-table-column label="容器" min-width="150">
                            <template #default="{ row }">{{ (row.container.names || []).join(', ') || row.container.id.slice(0, 12) }}</template>
                        </el-table-column>
                        <el-table-column prop="container.image" label="镜像" min-width="180" show-overflow-tooltip />
                        <el-table-column prop="container.status" label="状态" min-width="110" />
                        <el-table-column label="操作" width="170" fixed="right">
                            <template #default="{ row }">
                                <div class="table-actions">
                                    <el-button link type="primary" :disabled="busy" @click="operateFleetContainer(row, 'start')">启动</el-button>
                                    <el-button link type="primary" :disabled="busy" @click="operateFleetContainer(row, 'stop')">停止</el-button>
                                    <el-button link type="primary" :disabled="busy" @click="operateFleetContainer(row, 'restart')">重启</el-button>
                                </div>
                            </template>
                        </el-table-column>
                    </el-table>
                    <div class="helper-text">离线、未启用 Docker 或探测失败的节点会单独标记，不会被当作空容器列表。</div>
                </el-tab-pane>
            </el-tabs>
        </el-card>

        <el-card v-if="batchResults.length" class="section-card">
            <template #header>
                <div class="section-heading">
                    <span>最近批量{{ batchLabel(lastBatchAction) }}结果</span>
                    <el-button link @click="batchResults = []">关闭</el-button>
                </div>
            </template>
            <p class="helper-text">确认 {{ batchResults.filter(r => r.state === 'confirmed').length }} 台；
                其余请核对状态后再手动操作，不自动重试。</p>
            <el-table :data="batchResults" row-key="id">
                <el-table-column label="服务器" min-width="160">
                    <template #default="{ row }">{{ batchNames[row.id] || row.id }}</template>
                </el-table-column>
                <el-table-column label="执行结果" min-width="120">
                    <template #default="{ row }">
                        <el-tag :type="row.state === 'confirmed' ? 'success' : 'warning'">{{ batchResultLabel(row.state) }}</el-tag>
                    </template>
                </el-table-column>
                <el-table-column prop="code" label="结果代码" min-width="170" />
            </el-table>
        </el-card>

        <el-dialog v-model="showBatch" title="确认批量节点操作" width="min(520px, 95vw)" :close-on-click-modal="false">
            <p>即将{{ batchLabel(batchAction) }}以下 {{ batchTargets.length }} 台节点：</p>
            <div class="break-text">{{ batchTargets.map(n => n.displayName || n.name).join('、') }}</div>
            <p v-if="batchAction === 'revoke'" class="danger-text">吊销后不可重新启用，需要重新注册。不会关闭服务器或卸载 Agent。</p>
            <p v-else-if="batchAction === 'disable'" class="helper-text">禁用仅阻止主控发起新的管理操作，不会停止服务器。</p>
            <el-input v-if="batchAction === 'group'" v-model="batchGroup" maxlength="64" placeholder="输入分组名称，留空表示移除分组" />
            <template #footer>
                <el-button :disabled="busy" @click="showBatch = false">取消</el-button>
                <el-button :type="batchAction === 'revoke' ? 'danger' : 'primary'" :disabled="busy || !batchTargets.length" @click="executeBatch">确认执行</el-button>
            </template>
        </el-dialog>

        <el-card v-if="showInvitations" class="section-card">
            <template #header>
                <div class="section-heading">
                    <span>注册邀请记录</span>
                    <el-button size="small" :disabled="busy" @click="loadInvitations">刷新邀请</el-button>
                </div>
            </template>
            <el-table :data="invitations" row-key="id" empty-text="暂无邀请记录">
                <el-table-column prop="name" label="预注册名称" min-width="130" />
                <el-table-column prop="endpoint" label="目标地址" min-width="210" />
                <el-table-column prop="createdBy" label="创建人" width="120" />
                <el-table-column label="创建时间" min-width="165">
                    <template #default="{ row }">{{ formatTime(row.createdAt) }}</template>
                </el-table-column>
                <el-table-column label="过期时间" min-width="165">
                    <template #default="{ row }">{{ formatTime(row.expiresAt) }}</template>
                </el-table-column>
                <el-table-column label="状态" width="105">
                    <template #default="{ row }">
                        <el-tag :type="invitationTagType(row)" effect="light">{{ invitationLabel(row) }}</el-tag>
                    </template>
                </el-table-column>
                <el-table-column label="操作" width="100">
                    <template #default="{ row }">
                        <el-button
                            v-if="invitationCanRevoke(row)"
                            link
                            type="danger"
                            :disabled="busy"
                            @click="revokeInvitation(row)"
                        >撤销</el-button>
                    </template>
                </el-table-column>
            </el-table>
        </el-card>

        <FleetEnrollmentDialog
            v-model="showEnrollment"
            v-model:enrollment="enrollment"
            :busy="busy"
            :ssh-error="sshEnrollError"
            @create-invitation="createInvitation"
            @submit-enrollment="submitEnrollment"
            @copy-token="copyText"
            @quick-enroll="quickEnrollSSH"
        />

        <FleetNodeEditDialog v-model="showEdit" v-model:edit-form="editForm" :busy="busy" @save="saveNodeMetadata" />

        <el-drawer v-model="detailVisible" :title="detailTitle" size="min(920px, 96vw)" destroy-on-close>
            <div v-if="selected" class="detail-content">
                <div class="detail-status">
                    <el-tag :type="stateTagType(selected.state)">{{ stateLabel(selected.state) }}</el-tag>
                    <el-tag :type="connectivityTagType(selected.connectivity)">{{ connectivityLabel(selected.connectivity) }}</el-tag>
                    <span class="muted">{{ selected.endpoint }}</span>
                </div>
                <el-descriptions :column="2" border>
                    <el-descriptions-item label="节点名称">{{ selected.name }}</el-descriptions-item>
                    <el-descriptions-item label="显示名称">{{ selected.displayName || '—' }}</el-descriptions-item>
                    <el-descriptions-item label="分组">{{ selected.group || '未分组' }}</el-descriptions-item>
                    <el-descriptions-item label="探测延迟">{{ selected.connectivity === 'online' ? selected.probeLatencyMs + ' ms' : '—' }}</el-descriptions-item>
                    <el-descriptions-item label="节点 ID" :span="2"><span class="break-text">{{ selected.id }}</span></el-descriptions-item>
                    <el-descriptions-item label="备注" :span="2">{{ selected.remark || '—' }}</el-descriptions-item>
                    <el-descriptions-item label="注册时间">{{ formatTime(selected.createdAt) }}</el-descriptions-item>
                    <el-descriptions-item label="最后在线">{{ formatTime(selected.lastSeenAt) }}</el-descriptions-item>
                    <el-descriptions-item label="审批人">{{ selected.approvedBy || '—' }}</el-descriptions-item>
                    <el-descriptions-item label="审批时间">{{ formatTime(selected.approvedAt) }}</el-descriptions-item>
                    <el-descriptions-item label="最后探测">{{ formatTime(selected.lastProbeAt) }}</el-descriptions-item>
                    <el-descriptions-item label="更新于">{{ formatTime(selected.updatedAt) }}</el-descriptions-item>
                </el-descriptions>

                <div v-if="selected.state === 'approved' && health?.connectivity === 'online' && health?.health?.capabilities?.includes('panel-proxy')" class="native-entry">
                    <h3>原生 1Panel 管理</h3>
                    <p class="helper-text">切换至此服务器，复用原有页面和 API。切换前会重新校验节点状态及版本。</p>
                    <el-alert type="info" :closable="false" title="远端网络与防火墙规则修改均采用 Agent 侧 90 秒自动回滚租约与新连接确认机制。" />
                    <el-input v-model="workspaceQuery" clearable placeholder="搜索节点功能（文件、Docker、数据库等）" />
                    <el-empty v-if="!workspaceGroups.length" description="没有匹配的功能" />
                    <div v-for="group in workspaceGroups" :key="group.label" class="native-group">
                        <h4>{{ group.label }}</h4>
                        <div class="native-grid">
                            <el-button v-for="entry in group.entries" :key="entry.route" :disabled="busy" @click="openNative(selected, entry.route)">{{ entry.label }}</el-button>
                        </div>
                    </div>
                    <div class="detail-actions">
                        <el-button :disabled="busy" @click="openNativeTasks(selected)">任务中心</el-button>
                        <el-button :disabled="busy" @click="openBackupCenter(selected)">备份策略与历史</el-button>
                        <el-button v-if="health?.health?.capabilities?.includes('terminal-proxy')" :disabled="busy" @click="openFleetTerminal(selected)">远程终端</el-button>
                    </div>
                </div>
                <el-alert v-else type="warning" :closable="false" :title="selected.state !== 'approved' ? '节点未启用，不能进入远程管理。' : health?.connectivity !== 'online' ? '节点当前不可用，请检查连接或立即探测。' : '未检测到原生管理桥接能力，请检查 Agent 配置。'" />
                <div class="detail-actions">
                    <el-button :disabled="busy" @click="openNodeDetail(selected.id, selected)">刷新详情</el-button>
                    <el-button v-if="selected.state === 'pending'" type="primary" @click="showApprove = true">核验并审批</el-button>
                    <template v-if="selected.state === 'approved'">
                        <el-button v-if="certificateState === 'missing'" type="primary" :disabled="busy" @click="issueCertificate">签发 Agent 证书</el-button>
                        <el-button v-if="certificate && !certificate.expired" :disabled="busy" @click="exportPairing">导出配对文件</el-button>
                        <el-button v-if="certificate" :disabled="busy" @click="openRotation">{{ t('fleetDialogs.rotateCertificate') }}</el-button>
                        <el-button :disabled="busy" @click="probeCurrent">立即探测</el-button>
                        <el-button :disabled="busy" @click="changeNodeState('disable')">禁用节点</el-button>
                    </template>
                    <el-button v-if="selected.state === 'disabled'" type="success" :disabled="busy" @click="changeNodeState('enable')">重新启用</el-button>
                    <el-button v-if="selected.state !== 'revoked'" type="danger" plain :disabled="busy" @click="changeNodeState('revoke')">吊销节点</el-button>
                    <el-button v-if="selected.state === 'revoked'" type="danger" plain :disabled="busy" @click="deleteNode">删除记录</el-button>
                </div>

                <div v-if="selected.state === 'pending'" class="approve-panel">
                    <h3>证书申请核验</h3>
                    <p>请先在目标服务器通过独立可信渠道核对下面的 CSR SHA-256 指纹，再执行审批。</p>
                    <el-input :model-value="selected.csrFingerprint" readonly />
                    <el-button class="copy-button" @click="copyText(selected.csrFingerprint)">复制指纹</el-button>
                </div>

                <el-alert
                    v-if="certificateState === 'unavailable'"
                    :title="t('fleetDialogs.certificateUnavailable')"
                    type="warning"
                    :closable="false"
                >
                    <el-button text :disabled="busy" @click="retryCertificate">{{ t('fleetDialogs.auditRefresh') }}</el-button>
                </el-alert>
                <template v-if="certificate">
                    <h3>Agent 证书 <el-tag v-if="certificate.expired" type="danger">{{ t('fleetDialogs.certificateExpired') }}</el-tag></h3>
                    <el-descriptions :column="2" border>
                        <el-descriptions-item label="SHA-256 指纹" :span="2"><span class="break-text">{{ certificate.fingerprint }}</span></el-descriptions-item>
                        <el-descriptions-item label="有效期至">{{ formatTime(certificate.notAfter) }}</el-descriptions-item>
                        <el-descriptions-item label="控制平面 ID">{{ certificate.controlPlaneId }}</el-descriptions-item>
                    </el-descriptions>
                </template>

                <template v-if="health?.health">
                    <h3>主机运行状态</h3>
                    <div class="resource-grid">
                        <el-card shadow="never">
                            <span class="muted">主机名</span>
                            <strong>{{ health.health.hostname || '—' }}</strong>
                        </el-card>
                        <el-card shadow="never">
                            <span class="muted">系统架构</span>
                            <strong>{{ health.health.arch || '—' }}</strong>
                        </el-card>
                        <el-card shadow="never">
                            <span class="muted">CPU 核数</span>
                            <strong>{{ health.health.cpus }}</strong>
                        </el-card>
                        <el-card shadow="never">
                            <span class="muted">CPU 使用率</span>
                            <strong>{{ health.health.resources?.cpuPercent?.toFixed(1) ?? '—' }}%</strong>
                        </el-card>
                    </div>
                    <el-descriptions :column="2" border>
                        <el-descriptions-item label="操作系统" :span="2">{{ health.health.distributionName || [health.health.distribution, health.health.distributionVersion].filter(Boolean).join(' ') || health.health.os || '—' }}</el-descriptions-item>
                        <el-descriptions-item label="内存总量">{{ formatBytes(health.health.resources?.memoryTotal) }}</el-descriptions-item>
                        <el-descriptions-item label="可用内存">{{ formatBytes(health.health.resources?.memoryAvailable) }}</el-descriptions-item>
                        <el-descriptions-item label="根分区总量">{{ formatBytes(health.health.resources?.rootDiskTotal) }}</el-descriptions-item>
                        <el-descriptions-item label="根分区可用">{{ formatBytes(health.health.resources?.rootDiskFree) }}</el-descriptions-item>
                        <el-descriptions-item label="Agent 能力" :span="2">{{ health.health.capabilities?.join('、') || '未上报' }}</el-descriptions-item>
                        <template v-if="health.health.environment">
                            <el-descriptions-item label="软件包管理工具">{{ health.health.environment.packageManagers?.join('、') || '未检测到' }}</el-descriptions-item>
                            <el-descriptions-item label="systemd 环境">{{ health.health.environment.systemd ? '已检测到' : '未检测到' }}</el-descriptions-item>
                            <el-descriptions-item label="防火墙工具">{{ health.health.environment.firewallTools?.join('、') || '未检测到' }}</el-descriptions-item>
                            <el-descriptions-item label="SELinux">{{ health.health.environment.selinux === 'unknown' ? '未知 / 不可见' : health.health.environment.selinux }}</el-descriptions-item>
                            <el-descriptions-item label="网络工具" :span="2">{{ health.health.environment.networkTools?.join('、') || '未检测到' }}</el-descriptions-item>
                            <el-descriptions-item label="Docker Socket">{{ health.health.environment.dockerSocket ? '存在' : '未检测到' }}</el-descriptions-item>
                            <el-descriptions-item label="原生 Agent Socket">{{ health.health.environment.nativeAgentSocket ? '存在' : '未检测到' }}</el-descriptions-item>
                        </template>
                    </el-descriptions>
                    <p v-if="health.health.environment" class="helper-text">环境探测只反映 Agent 可见的工具与 Socket，不代表服务运行正常或具备修改权限；原生页面仍负责选择实际网络与防火墙后端。</p>
                </template>
                <el-empty v-else description="暂无主机快照，请对节点执行探测" />

                <template v-if="selected.state === 'approved' && health?.health">
                    <div class="subsection-heading">
                        <h3>历史资源指标（最近 24 小时）</h3>
                        <el-button size="small" :disabled="busy" @click="refreshMetricSamples">刷新历史</el-button>
                    </div>
                    <el-table :data="metricSamples" row-key="id" max-height="260" empty-text="暂无历史指标；需启用周期监控并等待采样">
                        <el-table-column label="采样时间" min-width="160">
                            <template #default="{ row }">{{ formatTime(row.observedAt) }}</template>
                        </el-table-column>
                        <el-table-column label="CPU" width="80">
                            <template #default="{ row }">{{ row.cpuPercent == null ? '—' : row.cpuPercent.toFixed(1) + '%' }}</template>
                        </el-table-column>
                        <el-table-column label="内存" width="90">
                            <template #default="{ row }">{{ row.memoryPercent == null ? '—' : row.memoryPercent.toFixed(1) + '%' }}</template>
                        </el-table-column>
                        <el-table-column label="磁盘" width="90">
                            <template #default="{ row }">{{ row.rootDiskPercent == null ? '—' : row.rootDiskPercent.toFixed(1) + '%' }}</template>
                        </el-table-column>
                        <el-table-column label="网络发送累计" min-width="115">
                            <template #default="{ row }">{{ formatBytes(row.networkBytesSent) }}</template>
                        </el-table-column>
                        <el-table-column label="网络接收累计" min-width="115">
                            <template #default="{ row }">{{ formatBytes(row.networkBytesRecv) }}</template>
                        </el-table-column>
                    </el-table>
                </template>

                <template v-if="selected.state === 'approved' && health?.health?.capabilities?.includes('docker')">
                    <div class="subsection-heading">
                        <h3>Docker 容器</h3>
                        <el-button size="small" :disabled="busy" @click="refreshContainers">刷新容器</el-button>
                    </div>
                    <el-table :data="containers" row-key="id" empty-text="尚未读取容器">
                        <el-table-column label="容器" min-width="145">
                            <template #default="{ row }">{{ (row.names || []).join(', ') || row.id.slice(0, 12) }}</template>
                        </el-table-column>
                        <el-table-column prop="image" label="镜像" min-width="140" show-overflow-tooltip />
                        <el-table-column prop="status" label="状态" min-width="110" />
                        <el-table-column label="操作" width="165">
                            <template #default="{ row }">
                                <el-button link :disabled="busy" @click="operate(row, 'start')">启动</el-button>
                                <el-button link :disabled="busy" @click="operate(row, 'stop')">停止</el-button>
                                <el-button link :disabled="busy" @click="operate(row, 'restart')">重启</el-button>
                            </template>
                        </el-table-column>
                    </el-table>
                    <div class="subsection-heading">
                        <h3>Docker 操作记录</h3>
                        <el-button size="small" :disabled="busy" @click="refreshOperations">刷新记录</el-button>
                    </div>
                    <el-table :data="operations" row-key="id" empty-text="暂无操作记录">
                        <el-table-column prop="createdAt" label="时间" min-width="155" />
                        <el-table-column prop="actor" label="操作人" width="100" />
                        <el-table-column prop="action" label="操作" width="90" />
                        <el-table-column prop="state" label="结果" width="100" />
                        <el-table-column label="任务" width="120">
                            <template #default="{ row }"><el-button v-if="row.resourceId && ['compose','app','backup'].includes(row.resourceType) && ['submitted','started','unknown'].includes(row.state)" link type="primary" :disabled="busy" @click="reconcileHistory(row)">核对任务</el-button></template>
                        </el-table-column>
                    </el-table>
                </template>
            </div>
        </el-drawer>

        <el-dialog v-model="showNativeBatch" title="多节点批量运维" width="min(720px, 96vw)" :close-on-click-modal="false">
            <p>目标节点：{{ nativeTargetNodes.map(row => row.displayName || row.name).join('、') }}</p>
            <el-form label-width="105px">
                <el-form-item label="操作类型">
                    <el-select v-model="nativeBatchAction" style="width: 100%">
                        <el-option label="Compose 创建" value="compose.create" />
                        <el-option label="Compose 创建并启动" value="compose.deploy" />
                        <el-option label="Compose 启停/重启" value="compose.operate" />
                        <el-option label="Compose 更新" value="compose.update" />
                        <el-option label="应用安装" value="app.install" />
                        <el-option label="已安装应用操作（更新/卸载/启停）" value="app.operate" />
                        <el-option label="创建备份" value="backup.create" />
                        <el-option label="创建定时备份策略" value="backup.schedule" />
                        <el-option label="恢复备份（危险操作）" value="backup.restore" />
                    </el-select>
                </el-form-item>
                <el-form-item v-if="composeCreateAction" label="配置方式">
                    <el-switch v-model="composeFormMode" active-text="Compose 表单" inactive-text="原生 JSON" :disabled="busy" />
                </el-form-item>
                <template v-if="!showRawNativeParams">
                    <el-form-item label="项目名称">
                        <el-input v-model="composeForm.name" :disabled="busy" placeholder="例如 my-service（小写字母、数字、连字符）" />
                    </el-form-item>
                    <el-form-item label="Compose YAML">
                        <el-input v-model="composeForm.file" type="textarea" :rows="9" :disabled="busy" placeholder="粘贴 docker-compose.yml 原文" />
                    </el-form-item>
                    <el-form-item label="公共 .env">
                        <el-input v-model="composeForm.env" type="textarea" :rows="4" :disabled="busy" placeholder="公共环境变量；各节点有独立配置时请填写下方完整 .env" />
                    </el-form-item>
                    <el-form-item v-for="node in nativeTargetNodes" :key="node.id" :label="node.displayName || node.name">
                        <el-input v-model="composeNodeEnv[node.id]" type="textarea" :rows="2" :disabled="busy" placeholder="本节点完整 .env；留空使用公共 .env" />
                    </el-form-item>
                    <el-form-item label="镜像拉取">
                        <el-switch v-model="composeForm.forcePull" active-text="强制拉取" :disabled="busy" />
                    </el-form-item>
                    <p class="helper-text">预检查调用目标 Agent 原生 Compose test，检查配置及项目名冲突。不会启动容器，正式部署时会重新检查。</p>
                </template>
                <el-form-item v-if="showRawNativeParams" label="逐节点参数" >
                    <el-switch v-model="nativePerNode" active-text="每台服务器独立参数" :disabled="busy" />
                </el-form-item>
                <el-form-item v-if="showRawNativeParams && !nativePerNode" label="原生 API 参数">
                    <el-input v-model="nativeBatchBody" type="textarea" :rows="10" :placeholder="'原生 API JSON；Compose 创建使用 name/from/file/env 参数，Agent 自动启动'" />
                </el-form-item>
                <template v-if="showRawNativeParams && nativePerNode">
                    <el-form-item v-for="node in nativeTargetNodes" :key="node.id" :label="node.displayName || node.name">
                        <el-input v-model="nativeBodies[node.id]" type="textarea" :rows="4" :disabled="busy" placeholder="本节点原生 API JSON" />
                    </el-form-item>
                </template>
                <el-form-item label="预检查">
                    <el-switch v-model="nativeBatchDryRun" active-text="仅预检查，不执行" />
                </el-form-item>
                <el-form-item v-if="!nativeBatchDryRun" label="操作确认">
                    <el-checkbox v-model="nativeBatchConfirm">我已核对各节点资源 ID、路径及参数，允许执行操作</el-checkbox>
                </el-form-item>
            </el-form>
            <el-alert v-if="nativeBatchAction === 'backup.schedule'" type="info" :closable="false" title="每个节点使用自己的原生计划任务和备份账号。支持目录、应用、网站、数据库；五字段 Cron 表达式按节点时区执行。请填写各节点实际资源和账号 ID，预检查仅验证时间表达式。" />
            <el-alert v-if="nativeBatchAction === 'backup.restore'" type="warning" :closable="false" title="恢复操作可能覆盖目标服务器现有数据。请先执行预检查，并确保有可用的独立备份。" />
            <el-table v-if="nativeBatchResults.length" :data="nativeBatchResults" row-key="nodeId">
                <el-table-column prop="nodeId" label="节点 ID" min-width="180" />
                <el-table-column prop="state" label="结果" width="110" />
                <el-table-column prop="code" label="说明" min-width="180" />
                <el-table-column label="任务" width="140">
                    <template #default="{ row }">
                        <el-button v-if="row.taskId && ['submitted','started'].includes(row.state)" link type="primary" :disabled="busy" @click="reconcileNative(row)">核对任务结果</el-button>
                        <el-button v-if="row.taskId" link @click="openNativeTaskCenter(row.nodeId)">日志</el-button>
                    </template>
                </el-table-column>
            </el-table>
            <template #footer>
                <el-button :disabled="busy" @click="showNativeBatch = false">关闭</el-button>
                <el-button type="primary" :disabled="busy || (!nativeBatchDryRun && !nativeBatchConfirm)" @click="submitNativeBatch">{{ nativeBatchDryRun ? '执行预检查' : '开始批量操作' }}</el-button>
            </template>
        </el-dialog>

        <el-dialog v-model="showAgentUpgrade" title="Fleet Agent 签名滚动升级" width="min(720px, 96vw)" :close-on-click-modal="false">
            <el-alert type="warning" :closable="false" title="仅接受 CI 生成的 Linux amd64/arm64 签名 ELF。每次只升级一台，等待新版本健康探测成功后才继续下一台；失败时停止后续节点。" />
            <el-alert v-if="upgradeNodes.length" type="info" :closable="false" :title="'已选 ' + upgradeNodes.length + ' 台服务器；本次升级只发送给与 ELF 架构匹配、在线且支持签名升级的节点。其他节点保持不变。'" />
            <el-table :data="upgradeNodes" row-key="id" max-height="200" v-loading="upgradeLoading">
                <el-table-column prop="name" label="目标节点" min-width="130" />
                <el-table-column prop="platform" label="系统" min-width="145" show-overflow-tooltip />
                <el-table-column prop="arch" label="架构" width="100" />
                <el-table-column label="本次升级" min-width="125">
                    <template #default="{row}">{{ !row.ready ? '不可用' : !artifactArch ? '等待选择文件' : row.arch === artifactArch ? '包含' : '其他架构，跳过' }}</template>
                </el-table-column>
            </el-table>
            <el-form label-width="110px">
                <el-form-item label="目标版本">
                    <el-input v-model="agentUpgradeVersion" placeholder="填写构建时设置的版本，例如 Git commit SHA" />
                </el-form-item>
                <el-form-item label="签名">
                    <el-input v-model="agentUpgradeSignature" type="textarea" :rows="3" placeholder="填写对应 .sig.b64 文件内容" />
                </el-form-item>
                <el-form-item label="升级文件">
                    <el-upload :auto-upload="false" :limit="1"  :on-change="onAgentArtifactChange" :on-remove="clearAgentArtifact">
                        <el-button>选择签名 Agent 二进制</el-button>
                        <template #tip><div class="el-upload__tip">必须与签名、版本、目标节点 CPU 架构匹配。</div></template>
                    </el-upload>
                    <span v-if="agentArtifact" class="helper-text">{{ agentArtifact.name }} · {{ formatBytes(agentArtifact.size) }} · {{ artifactArch || '无法识别架构' }} · 匹配 {{ upgradeTargets.length }} 台</span>
                </el-form-item>
                <el-form-item label="预检查">
                    <el-switch v-model="agentUpgradeDryRun" active-text="只验证签名及节点能力，不升级" />
                </el-form-item>
                <el-form-item label="执行确认">
                    <el-checkbox v-model="agentUpgradeConfirm">我已确认目标节点、版本、签名和架构匹配，并允许逐台重启 Agent</el-checkbox>
                </el-form-item>
            </el-form>
            <el-table v-if="agentUpgradeResults.length" :data="agentUpgradeResults" row-key="nodeId">
                <el-table-column prop="nodeId" label="节点 ID" min-width="180" />
                <el-table-column prop="state" label="结果" width="110" />
                <el-table-column prop="code" label="说明" min-width="180" />
            </el-table>
            <template #footer>
                <el-button :disabled="busy" @click="showAgentUpgrade = false">关闭</el-button>
                <el-button type="primary" :disabled="busy || upgradeLoading || !agentArtifact || !upgradeTargets.length || !agentUpgradeVersion || !agentUpgradeSignature || (!agentUpgradeDryRun && !agentUpgradeConfirm)" @click="submitAgentUpgrade">{{ agentUpgradeDryRun ? '验证签名与节点能力' : '开始滚动升级' }}</el-button>
            </template>
        </el-dialog>

        <el-dialog v-model="showFileTransfer" title="跨服务器文件传输" width="min(650px, 96vw)" :close-on-click-modal="false">
            <el-form label-width="115px">
                <el-form-item label="源服务器">
                    <el-select v-model="fileTransfer.sourceNodeId" style="width: 100%">
                        <el-option v-for="node in transferNodes" :key="node.id" :label="node.displayName || node.name" :value="node.id" />
                    </el-select>
                </el-form-item>
                <el-form-item label="源文件绝对路径">
                    <el-input v-model="fileTransfer.sourcePath" placeholder="/opt/data/archive.tar.zst" />
                </el-form-item>
                <el-form-item label="目标服务器">
                    <el-select v-model="fileTransfer.destinationNodeId" style="width: 100%">
                        <el-option v-for="node in transferNodes" :key="node.id" :label="node.displayName || node.name" :value="node.id" />
                    </el-select>
                </el-form-item>
                <el-form-item label="目标目录">
                    <el-input v-model="fileTransfer.destinationDir" placeholder="/opt/backup" />
                </el-form-item>
                <el-form-item label="覆盖同名文件">
                    <el-switch v-model="fileTransfer.overwrite" />
                </el-form-item>
                <el-form-item label="后台执行">
                    <el-checkbox v-model="fileTransfer.background">提交后可关闭页面（需启用 Fleet monitor）</el-checkbox>
                </el-form-item>
                <el-form-item label="确认执行">
                    <el-checkbox v-model="fileTransfer.confirm">我已核对源路径、目标服务器及目标目录</el-checkbox>
                </el-form-item>
            </el-form>
            <el-alert v-if="fileTransferResult" :type="fileTransferResult.state === 'confirmed' ? 'success' : 'info'" :closable="false" :title="fileTransferResult.state === 'queued' ? ('已进入后台队列：' + fileTransferResult.fileName + '，请在任务中心查看进度') : fileTransferResult.state === 'confirmed' ? ('传输校验成功：' + fileTransferResult.fileName + ' · SHA-256 ' + fileTransferResult.sha256) : ('源文件：' + fileTransferResult.fileName + ' · ' + formatBytes(fileTransferResult.size) + (fileTransferResult.destinationExists ? ' · 目标同名文件已存在，将覆盖' : ' · 目标目录可访问，未发现同名文件'))" />
            <template #footer>
                <el-button :disabled="busy" @click="preflightFileTransfer">预检查</el-button>
                <el-button :disabled="busy" @click="showFileTransfer = false">关闭</el-button>
                <el-button type="primary" :disabled="busy || !fileTransfer.confirm" @click="executeFileTransfer">开始传输</el-button>
            </template>
        </el-dialog>

        <FleetApprovalDialog
            v-model="showApprove"
            v-model:fingerprint="approvalFingerprint"
            :expected-fingerprint="selected?.csrFingerprint"
            :busy="busy"
            @approve="approveNode"
        />
        <FleetCertificateInventoryDialog v-model="showCertificateInventory" @select="openNodeDetail" />
        <FleetAuditDialog v-model="showAudit" />
        <FleetOperationCenter v-model="showOperationCenter" />
        <FleetAppCenter v-model="showAppCenter" :groups="groups" :targets="selectedRows.filter(row => row.state === 'approved')" />
        <FleetBackupCenter v-model="showBackupCenter" :groups="groups" :target="backupTarget" />
        <FleetImagePlatform v-model="showImagePlatform" :targets="selectedRows.filter(row=>row.state==='approved')" />
        <FleetMetricCenter v-model="showMetricCenter" :nodes="resourceNodes" />
        <FleetCertificateRotationDialog
            v-if="rotationTarget"
            v-model="showRotation"
            :node="rotationTarget.node"
            :fingerprint="rotationTarget.fingerprint"
            @refresh="refreshAfterRotation"
        />
        <el-dialog v-model="terminalVisible" :title="'远程终端 · ' + terminalNodeLabel" width="min(1000px, 96vw)" destroy-on-close :close-on-click-modal="false" @opened="connectFleetTerminal" @close="closeFleetTerminal">
            <Terminal v-if="terminalVisible" ref="fleetTerminalRef" style="height: 60vh" />
        </el-dialog>
    </section>
</template>

<script setup lang="ts">
import { isAxiosError } from 'axios';
import { useI18n } from 'vue-i18n';
import FleetAuditDialog from './FleetAuditDialog.vue';
import FleetOperationCenter from './FleetOperationCenter.vue';
import FleetAppCenter from './FleetAppCenter.vue';
import FleetBackupCenter from './FleetBackupCenter.vue';
import FleetImagePlatform from './FleetImagePlatform.vue';
import FleetMetricCenter from './FleetMetricCenter.vue';
import FleetCertificateInventoryDialog from './FleetCertificateInventoryDialog.vue';
import FleetCertificateRotationDialog from './FleetCertificateRotationDialog.vue';
import { downloadFleetPairing } from './pairing-download';
import FleetApprovalDialog from './FleetApprovalDialog.vue';
import FleetNodeEditDialog from './FleetNodeEditDialog.vue';
import FleetEnrollmentDialog from './FleetEnrollmentDialog.vue';
import { computed, onMounted, onUnmounted, ref } from 'vue';
import Terminal from '@/components/terminal/index.vue';
import bus from '@/global/bus';
import { fleetNavigationGroups, isFleetDestination } from '@/utils/fleet-navigation';
import { useGlobalStore } from '@/composables/useGlobalStore';
import {
    fleetSummary, fleetGroups, fleetNodes, fleetNodeDetail, fleetHealth, fleetCertificate, fleetInvitations, fleetRevokeInvitation, fleetQuickEnrollSSH,
    fleetContainers, fleetOperations, fleetPost, fleetInvite, fleetConsume, fleetDelete, fleetPatch, fleetBatch,
    fleetMetrics, fleetContainerInventory, fleetResourceInventory, fleetBatchDockerAction, fleetBatchNative, fleetReconcileNativeTask, fleetTransferFile, fleetBatchAgentUpgrade,
    type FleetPairing, type FleetNode, type FleetNodeQuery, type FleetNodeSummary, type FleetInvitation, type FleetCertificate, type FleetSSHEnrollRequest,
    type FleetHealth, type FleetContainer, type FleetOperation, type FleetAction, type FleetBatchAction, type FleetBatchResult,
    type FleetMetricSample, type FleetContainerInventory, type FleetResourceNode, type FleetInventoryContainer, type FleetNativeAction, type FleetBatchOperationResult,
} from '@/api/modules/fleet';

const { currentNode } = useGlobalStore();
const { t } = useI18n();
const terminalVisible = ref(false);
const terminalNode = ref('');
const terminalFleetNodeID = ref('');
const terminalNodeLabel = ref('');
const fleetTerminalRef = ref<InstanceType<typeof Terminal>>();
function openFleetTerminal(node: FleetNode) {
    if (busy.value || terminalVisible.value || node.state !== 'approved' || node.connectivity !== 'online') return;
    terminalNode.value = node.name;
    terminalFleetNodeID.value = node.id;
    terminalNodeLabel.value = node.displayName || node.name;
    terminalVisible.value = true;
}
function connectFleetTerminal() {
    if (!terminalVisible.value || !terminalNode.value) return;
    fleetTerminalRef.value?.acceptParams({
        endpoint: '/api/v2/hosts/terminal/local',
        args: new URLSearchParams({ operateNode: terminalNode.value, fleetNodeId: terminalFleetNodeID.value }).toString(),
        error: '', initCmd: '',
    });
}
function closeFleetTerminal() {
    fleetTerminalRef.value?.onClose();
    terminalNode.value = '';
    terminalFleetNodeID.value = '';
}
function openNative(node: FleetNode, route: string) {
    if (busy.value || node.state !== 'approved' || node.connectivity !== 'online' || !isFleetDestination(route, node.name)) return;
    bus.emit('fleet:open-node', { name: node.name, route, nodeId: node.id });
}
function openNativeTasks(node: FleetNode) {
    if (busy.value || node.state !== 'approved' || node.connectivity !== 'online') return;
    bus.emit('fleet:open-tasks', { name: node.name, id: node.id });
}
function returnToCore() {
    if (busy.value) return;
    bus.emit('fleet:open-node', { name: 'local', route: 'FleetManagement' });
}
const pageSize = 50;
const pageIndex = ref(0);
const cursors = ref<string[]>(['']);
const hasNextPage = ref(false);
const nodes = ref<FleetNode[]>([]);
const selectedRows = ref<FleetNode[]>([]);
const nodeTable = ref<{ clearSelection: () => void }>();
const autoRefresh = ref(true);
const showBatch = ref(false);
const batchAction = ref<FleetBatchAction>('disable');
const lastBatchAction = ref<FleetBatchAction>('disable');
const batchGroup = ref('');
const batchTargets = ref<FleetNode[]>([]);
const batchResults = ref<FleetBatchResult[]>([]);
const batchNames = ref<Record<string, string>>({});
let refreshTimer: number | undefined;
const groups = ref<string[]>([]);
const invitations = ref<FleetInvitation[]>([]);
const summary = ref<FleetNodeSummary>({
    total: 0, pending: 0, approved: 0, disabled: 0, revoked: 0,
    online: 0, stale: 0, unreachable: 0, unconfigured: 0, unknown: 0,
});
const filters = ref({ q: '', state: '', connectivity: '', group: '' });
const appliedFilters = ref({ ...filters.value });
const selected = ref<FleetNode>();
const health = ref<FleetHealth>();
const certificate = ref<FleetCertificate>();
const certificateState = ref<'idle' | 'missing' | 'ready' | 'unavailable'>('idle');
const showAudit = ref(false);
const showOperationCenter = ref(false);
const showAppCenter = ref(false);
const showBackupCenter = ref(false);
const showImagePlatform=ref(false);
const backupTarget = ref<FleetNode>();
function openBackupCenter(node?: FleetNode){ backupTarget.value=node;showBackupCenter.value=true; }
const workspaceQuery = ref('');
const workspaceGroups = computed(() => {
    const q=workspaceQuery.value.trim().toLowerCase();
    return fleetNavigationGroups.map(group=>({label:group.label,entries:group.entries.filter(entry=>!q||group.label.toLowerCase().includes(q)||entry.label.toLowerCase().includes(q)||entry.route.toLowerCase().includes(q))})).filter(group=>group.entries.length);
});
const showMetricCenter = ref(false);
const showCertificateInventory = ref(false);
const showRotation = ref(false);
const rotationTarget = ref<{ node: FleetNode; fingerprint: string }>();
const containers = ref<FleetContainer[]>([]);
const metricSamples = ref<FleetMetricSample[]>([]);
const fleetInventory = ref<FleetContainerInventory>({ nodes: [], containers: [] });
const resourceNodes = ref<FleetResourceNode[]>([]);
const resourceAfter = ref('');
const resourceGroup = ref('');
const resourceTotals = computed(() => resourceNodes.value.reduce((sum, node) => {
    if (node.connectivity !== 'online') return sum;
    sum.cpus += node.cpus || 0;
    if (node.resources) {
        sum.samples++;
        sum.memory += node.resources.memoryTotal;
        sum.disk += node.resources.rootDiskTotal;
    }
    return sum;
}, { cpus: 0, samples: 0, memory: 0, disk: 0 }));
const chosenContainers = ref<FleetInventoryContainer[]>([]);
const dockerBatchResults = ref<FleetBatchOperationResult[]>([]);
const containerActions: FleetAction[] = ['start','stop','restart'];
function onContainerSelection(rows: FleetInventoryContainer[]) { chosenContainers.value = rows; }
async function loadResources(append = false) {
    const page = (await fleetResourceInventory(append ? resourceAfter.value : '', resourceGroup.value)).data;
    resourceNodes.value = append ? [...resourceNodes.value, ...page.nodes] : page.nodes;
    resourceAfter.value = page.nextAfter || '';
}
function refreshResources() { return run(() => loadResources()); }
function moreResources() { return run(() => loadResources(true)); }
function batchSelectedContainers(action: FleetAction) {
    return run(async () => {
        const rows = [...chosenContainers.value];
        if (!rows.length || rows.length > 50) return;
        const targets = rows.map(row => ({ nodeId: row.nodeId, containerId: row.container.id }));
        const checks = (await fleetBatchDockerAction(targets, action, true)).data || [];
        dockerBatchResults.value = checks;
        if (checks.length !== targets.length || checks.some(item => item.state !== 'ready')) return;
        if (!window.confirm('对已核验的 ' + targets.length + ' 个容器执行 ' + action + '？')) return;
        try {
            dockerBatchResults.value = (await fleetBatchDockerAction(targets, action)).data || [];
        } catch {
            dockerBatchResults.value = targets.map(item => ({ ...item, state: 'unknown', code: 'REQUEST_UNCONFIRMED' }));
        }
        fleetInventory.value = (await fleetContainerInventory()).data;
        containerInventoryNextAfter.value = fleetInventory.value.nextAfter || '';
    });
}
const containerInventoryNextAfter = ref('');
const showNativeBatch = ref(false);
const nativeBatchAction = ref<FleetNativeAction>('compose.deploy');
const composeFormMode = ref(true);
const composeForm = ref({ name: '', file: '', env: '', forcePull: false });
const composeNodeEnv = ref<Record<string,string>>({});
const composeCreateAction = computed(() => ['compose.create', 'compose.deploy'].includes(nativeBatchAction.value));
const showRawNativeParams = computed(() => !composeCreateAction.value || !composeFormMode.value);
const nativeBatchBody = ref('{}');
const nativeTargetNodes = ref<FleetNode[]>([]);
const nativePerNode = ref(true);
const nativeBodies = ref<Record<string,string>>({});
const nativeBatchDryRun = ref(true);
const nativeBatchConfirm = ref(false);
const nativeBatchResults = ref<FleetBatchOperationResult[]>([]);
const showFileTransfer = ref(false);
const showAgentUpgrade = ref(false);
const agentUpgradeVersion = ref('');
const agentUpgradeSignature = ref('');
const agentArtifact = ref<File>();
const artifactArch = ref('');
const upgradeLoading = ref(false);
const upgradeNodes = ref<Array<{id:string;name:string;arch:string;platform:string;ready:boolean}>>([]);
const upgradeTargets = computed(()=>upgradeNodes.value.filter(node=>node.ready && !!artifactArch.value && node.arch===artifactArch.value).map(node=>node.id));
let upgradeGeneration=0;
let artifactGeneration=0;
const agentUpgradeDryRun = ref(true);
const agentUpgradeConfirm = ref(false);
const agentUpgradeResults = ref<FleetBatchOperationResult[]>([]);
const fileTransfer = ref({ sourceNodeId: '', destinationNodeId: '', sourcePath: '', destinationDir: '', overwrite: false, confirm: false, background: false });
const fileTransferResult = ref<{ state: string; fileName?: string; sha256?: string; size?: number; destinationExists?: boolean }>();
const transferNodes = computed(() => nodes.value.filter(node => node.state === 'approved' && node.connectivity === 'online'));
const operations = ref<FleetOperation[]>([]);
const busy = ref(false);
const error = ref('');
const notice = ref('');
const activeMainTab = ref<'nodes' | 'resources' | 'containers'>('nodes');
const showEnrollment = ref(false);
const sshEnrollError = ref('');
const showInvitations = ref(false);
const showEdit = ref(false);
const detailVisible = ref(false);
const showApprove = ref(false);
const approvalFingerprint = ref('');
const editForm = ref({ id: '', displayName: '', group: '', remark: '' });
const enrollment = ref({ name: '', endpoint: '', token: '', csr: '' });

const detailTitle = computed(() => selected.value ? '节点工作台 · ' + (selected.value.displayName || selected.value.name) : '服务器详情');

async function run(fn: () => Promise<void>) {
    if (busy.value) return;
    busy.value = true;
    error.value = '';
    notice.value = '';
    try {
        await fn();
    } catch {
        error.value = '操作失败或结果尚未确认。请刷新节点状态和操作记录后再决定是否重试。';
    } finally {
        busy.value = false;
    }
}

function currentQuery(): FleetNodeQuery {
    const query: FleetNodeQuery = { limit: pageSize, after: cursors.value[pageIndex.value] || '' };
    if (appliedFilters.value.q.trim()) query.q = appliedFilters.value.q.trim();
    if (appliedFilters.value.state) query.state = appliedFilters.value.state;
    if (appliedFilters.value.connectivity) query.connectivity = appliedFilters.value.connectivity;
    if (appliedFilters.value.group) query.group = appliedFilters.value.group;
    return query;
}

async function loadNodes() {
    const { data } = await fleetNodes(currentQuery());
    nodes.value = data || [];
    hasNextPage.value = nodes.value.length === pageSize;
    nodeTable.value?.clearSelection();
    selectedRows.value = [];
    if (pageIndex.value > 0 && nodes.value.length === 0) {
        pageIndex.value--;
        cursors.value = cursors.value.slice(0, pageIndex.value + 1);
        await loadNodes();
        return;
    }
    if (selected.value) {
        const refreshed = nodes.value.find((node) => node.id === selected.value?.id);
        if (refreshed) selected.value = refreshed;
        else if (filters.value.state || filters.value.group || filters.value.q || filters.value.connectivity) {
            // Keep the detail drawer open even if the active list filter hides this node.
        }
    }
}

async function loadSummary() {
    summary.value = (await fleetSummary()).data;
}
async function loadGroups() {
    groups.value = (await fleetGroups()).data || [];
}
async function loadInvitations() {
    invitations.value = (await fleetInvitations()).data || [];
}
async function refreshAll() {
    await Promise.all([loadSummary(), loadGroups(), loadNodes(), loadResources()]);
    if (showInvitations.value) await loadInvitations();
}
function refreshAllAction() {
    return run(refreshAll);
}
function applyFilters() {
    if (busy.value) return;
    appliedFilters.value = { ...filters.value };
    pageIndex.value = 0;
    cursors.value = [''];
    return run(loadNodes);
}
function resetFilters() {
    if (busy.value) return;
    filters.value = { q: '', state: '', connectivity: '', group: '' };
    appliedFilters.value = { ...filters.value };
    pageIndex.value = 0;
    cursors.value = [''];
    return run(loadNodes);
}
function nextPage() {
    if (!hasNextPage.value || nodes.value.length === 0) return;
    cursors.value = [...cursors.value.slice(0, pageIndex.value + 1), nodes.value[nodes.value.length - 1].id];
    pageIndex.value++;
    return run(loadNodes);
}
function previousPage() {
    if (pageIndex.value === 0) return;
    pageIndex.value--;
    return run(loadNodes);
}
function selectionChanged(rows: FleetNode[]) {
    selectedRows.value = rows;
}
function batchLabel(action: FleetBatchAction) {
    return action === 'enable' ? '启用' : action === 'disable' ? '禁用' : action === 'revoke' ? '吊销' : '调整分组';
}
function batchResultLabel(state: FleetBatchResult['state']) {
    return state === 'confirmed' ? '已确认' : state === 'rejected' ? '已拒绝' : state === 'not_attempted' ? '未执行' : '结果未知';
}
function openBatch(action: FleetBatchAction) {
    if (busy.value) return;
    batchAction.value = action;
    batchGroup.value = '';
    batchTargets.value = selectedRows.value.filter(n => action === 'enable' ? n.state === 'disabled' : action === 'disable' ? n.state === 'approved' : n.state !== 'revoked');
    showBatch.value = batchTargets.value.length > 0;
}
function executeBatch() {
    return run(async () => {
        const targets = [...batchTargets.value];
        const action = batchAction.value;
        if (!targets.length) return;
        lastBatchAction.value = action;
        batchNames.value = Object.fromEntries(targets.map(n => [n.id, n.displayName || n.name]));
        try {
            batchResults.value = (await fleetBatch(targets.map(n => n.id), action, batchGroup.value.trim())).data || [];
        } catch {
            batchResults.value = targets.map(n => ({ id: n.id, state: 'unknown', code: 'REQUEST_UNCONFIRMED' }));
            error.value = '批量请求结果未确认，请核对各节点实际状态。';
        } finally {
            showBatch.value = false;
            await refreshAll();
            if (detailVisible.value && selected.value) {
                const id = selected.value.id;
                selected.value = (await fleetNodeDetail(id)).data;
                clearDetailData();
                health.value = (await fleetHealth(id)).data;
                if (selected.value.state === 'approved') await loadCertificate(id);
            }
        }
    });
}
function probeSelected() {
    return run(async () => {
        const targets = selectedRows.value.filter((node) => node.state === 'approved');
        if (!targets.length) return;
        let cursor = 0;
        let succeeded = 0;
        let failed = 0;
        const worker = async () => {
            while (true) {
                const index = cursor++;
                if (index >= targets.length) return;
                try {
                    await fleetPost(targets[index].id, 'probe');
                    succeeded++;
                } catch {
                    failed++;
                }
            }
        };
        await Promise.all(Array.from({ length: Math.min(4, targets.length) }, () => worker()));
        await Promise.all([loadNodes(), loadSummary()]);
        notice.value = '所选节点探测完成：' + succeeded + ' 台成功，' + failed + ' 台失败。';
    });
}
function clearDetailData() {
    health.value = undefined;
    certificate.value = undefined;
    certificateState.value = 'idle';
    containers.value = [];
    operations.value = [];
    metricSamples.value = [];
    approvalFingerprint.value = '';
}
function openDetail(node: FleetNode) {
    return openNodeDetail(node.id, node);
}
function openNodeDetail(id: string, node?: FleetNode) {
    return run(async () => {
        selected.value = node;
        workspaceQuery.value = '';
        clearDetailData();
        if (node) detailVisible.value = true;
        const [detail, status] = await Promise.all([fleetNodeDetail(id), fleetHealth(id)]);
        selected.value = detail.data;
        health.value = status.data;
        detailVisible.value = true;
        if (selected.value.state === 'approved') {
            await loadCertificate(id);
            try { metricSamples.value = (await fleetMetrics(id)).data || []; } catch { metricSamples.value = []; }
            operations.value = (await fleetOperations(id)).data || [];
        }
    });
}
function editNode(node: FleetNode) {
    editForm.value = {
        id: node.id,
        displayName: node.displayName || '',
        group: node.group || '',
        remark: node.remark || '',
    };
    showEdit.value = true;
}
function saveNodeMetadata() {
    return run(async () => {
        const value = editForm.value;
        await fleetPatch(value.id, {
            displayName: value.displayName,
            group: value.group,
            remark: value.remark,
        });
        showEdit.value = false;
        await Promise.all([loadNodes(), loadGroups(), loadSummary()]);
        if (selected.value?.id === value.id) {
            selected.value = (await fleetNodeDetail(value.id)).data;
        }
        notice.value = '服务器信息已保存。';
    });
}
function openEnrollment() {
    enrollment.value = { name: '', endpoint: '', token: '', csr: '' };
    sshEnrollError.value = '';
    showEnrollment.value = true;
}
function createInvitation() {
    return run(async () => {
        const result = (await fleetInvite(enrollment.value.name.trim(), enrollment.value.endpoint.trim())).data;
        enrollment.value.token = result.token;
        await loadInvitationsIfVisible();
        notice.value = '一次性邀请已生成，请尽快在目标服务器完成 CSR 注册。';
    });
}
async function loadInvitationsIfVisible() {
    if (showInvitations.value) await loadInvitations();
}
function submitEnrollment() {
    return run(async () => {
        const node = (await fleetConsume(enrollment.value.token.trim(), enrollment.value.csr.trim())).data;
        enrollment.value.token = '';
        enrollment.value.csr = '';
        showEnrollment.value = false;
        await Promise.all([loadNodes(), loadSummary(), loadGroups()]);
        await openDetailAfterMutation(node.id);
        notice.value = '注册申请已提交，等待管理员核验 CSR 指纹。';
    });
}
function formatSSHEnrollError(err: unknown): string {
    const data = isAxiosError(err) ? (err.response?.data as { message?: string; detail?: string } | undefined) : (err as { message?: string; detail?: string } | undefined);
    const code = data?.message || '';
    const detail = data?.detail ? `（${data.detail}）` : '';
    const labels: Record<string, string> = {
        FLEET_INVALID_INPUT: '参数无效：请检查节点名称、监听地址（须为内网/组网 IP:端口）及 SSH 信息。',
        FLEET_CA_UNAVAILABLE: '主控端 Fleet CA 未就绪，请检查 PANEL_FLEET_CA_DIR 与 PANEL_FLEET_CONTROL_PLANE_ID 配置。',
        FLEET_STATE_CONFLICT: '节点名称或地址已存在冲突，请更换节点名称或先清理旧节点。',
        SSH_CONNECT_FAILED: 'SSH 连接失败，请检查被控端 IP、端口、root 密码/私钥及网络连通性。',
        SSH_TARGET_UNSUPPORTED: '目标服务器不支持（需要 Linux + systemd）。',
        SSH_ARCH_UNSUPPORTED: '目标服务器 CPU 架构不支持（仅支持 amd64 / arm64）。',
        SSH_NATIVE_AGENT_SOCKET_MISSING: '目标服务器缺少 /etc/1panel/agent.sock 且主控端未找到对应架构的 1panel-agent 二进制。',
        SSH_NATIVE_AGENT_START_FAILED: '自动下发并启动被控端 1panel-agent.service 失败，请在目标机查看 journalctl -u 1panel-agent.service。',
        SSH_AGENT_BINARY_MISSING: '目标服务器缺少 fleet-agent 且主控端未找到对应架构二进制。',
        SSH_UPLOAD_FAILED: '通过 SSH 上传 fleet-agent 失败。',
        SSH_BOOTSTRAP_FAILED: '在目标服务器生成私钥/CSR 失败。',
        SSH_PAIRING_INSTALL_FAILED: '导入配对证书失败。',
        SSH_HOST_KEY_CHANGED: 'SSH 主机指纹不匹配或已变更，已拒绝认证。请通过可信控制台核验。',
        SSH_SUDO_REQUIRED: '普通用户必须具备免交互 sudo 权限。',
        SSH_EXISTING_FLEET_INSTALLATION: '目标已有 Fleet 配对或服务，禁止自动覆盖，请使用恢复流程。',
        SSH_EXISTING_NATIVE_INSTALLATION: '目标已有未运行的 1Panel 安装，请先修复原服务。',
        SSH_RESOURCES_PREFLIGHT_FAILED: '目标监听地址未绑定、端口被占用、磁盘不足或缺少 ip/ss 工具，请检查目标机。',
        SSH_EXISTING_BINARY_UNSAFE: '目标已有不安全的 Fleet Agent 文件，请在目标机检查文件归属及权限。',
        SSH_PREFLIGHT_FAILED: '系统工具不满足预检要求。',
        SSH_ENROLLMENT_BUSY: '已有 SSH 接入正在进行。',
        SSH_RESUME_CONFLICT: '安装记录、节点身份或 SSH 指纹不匹配，禁止自动恢复。',
        SSH_PAIRING_RECOVERY_CONFLICT: '目标配对状态无法确认，请检查原节点身份，禁止覆盖。',
        SSH_SERVICE_START_FAILED: '启动 fleet-agent.service 失败，请在目标机查看 journalctl -u fleet-agent.service。',
        SSH_VERIFIED_RELEASE_MISSING: '主控缺少本次接入所需的签名发行包，请在发行中心导入后重试。',
        SSH_UPDATER_PREFLIGHT_FAILED: '空白子节点需要 /usr/bin/python3、tar 和 sha256sum，请补齐后重试。',
        SSH_UPDATER_INSTALL_FAILED: '节点接入已保留，请检查目标机的 Fleet Agent 和 Updater 服务，再从同一条 SSH 安装记录恢复。',
    };
    return (labels[code] || code || '一键接入失败，请检查 SSH 连接与主控日志。') + detail;
}
async function quickEnrollSSH(payload: FleetSSHEnrollRequest) {
    if (busy.value) return;
    busy.value = true;
    sshEnrollError.value = '';
    error.value = '';
    notice.value = '';
    try {
        const res = (await fleetQuickEnrollSSH(payload)).data;
        showEnrollment.value = false;
        await Promise.all([loadNodes(), loadSummary(), loadGroups(), loadResources()]);
        await openDetailAfterMutation(res.node.id);
        notice.value = res.probed
            ? `节点 ${res.node.name} 已配对${res.updaterConfigured ? '并配置独立 Updater' : ''}，探测在线（${res.latencyMs} ms）。`
            : `节点 ${res.node.name} 已自动完成证书签发与服务启动，但初次探测未通，请检查防火墙，随后从 SSH 安装记录恢复验证。`;
    } catch (err) {
        sshEnrollError.value = formatSSHEnrollError(err);
    } finally {
        busy.value = false;
    }
}
async function openDetailAfterMutation(id: string) {
    const node = (await fleetNodeDetail(id)).data;
    selected.value = node;
    clearDetailData();
    detailVisible.value = true;
    health.value = (await fleetHealth(id)).data;
}
function approveNode() {
    return run(async () => {
        const node = selected.value;
        if (!node || approvalFingerprint.value !== node.csrFingerprint) return;
        await fleetPost(node.id, 'approve', { fingerprint: approvalFingerprint.value });
        showApprove.value = false;
        approvalFingerprint.value = '';
        await Promise.all([loadNodes(), loadSummary()]);
        selected.value = (await fleetNodeDetail(node.id)).data;
        notice.value = '节点已审批。下一步请签发证书并导入配对文件。';
    });
}
async function loadCertificate(id: string) {
    certificate.value = undefined;
    certificateState.value = 'idle';
    try {
        certificate.value = (await fleetCertificate(id)).data;
        certificateState.value = 'ready';
    } catch (requestError) {
        certificateState.value = isAxiosError(requestError) && requestError.response?.status === 404
            ? 'missing'
            : 'unavailable';
    }
}
function retryCertificate() {
    const node = selected.value;
    if (node?.state === 'approved') return run(() => loadCertificate(node.id));
}
function openRotation() {
    const node = selected.value;
    if (!node || node.state !== 'approved' || !certificate.value) return;
    rotationTarget.value = { node, fingerprint: certificate.value.fingerprint };
    showRotation.value = true;
}
function refreshAfterRotation(id: string) {
    return run(async () => {
        if (selected.value?.id !== id) return;
        await loadCertificate(id);
        const [detail, status] = await Promise.all([fleetNodeDetail(id), fleetHealth(id), loadNodes(), loadSummary()]);
        selected.value = detail.data;
        health.value = status.data;
        containers.value = [];
    });
}
function issueCertificate() {
    return run(async () => {
        const node = selected.value;
        if (!node || node.state !== 'approved' || certificateState.value !== 'missing') return;
        await fleetPost(node.id, 'certificate');
        await loadCertificate(node.id);
        notice.value = 'Agent 证书已签发。下一步导出配对文件，并在目标服务器导入。';
    });
}
function probeCurrent() {
    return run(async () => {
        const node = selected.value;
        if (!node || node.state !== 'approved') return;
        try {
            await fleetPost(node.id, 'probe');
        } finally {
            await Promise.all([loadNodes(), loadSummary()]);
            health.value = (await fleetHealth(node.id)).data;
            selected.value = (await fleetNodeDetail(node.id)).data;
        }
    });
}
function exportPairing() {
    return run(async () => {
        const node = selected.value;
        if (!node || node.state !== 'approved') return;
        const { data } = await fleetPost<FleetPairing>(node.id, 'pairing');
        downloadFleetPairing(data);
        notice.value = data.caFingerprint
            ? '配对文件已导出。CA SHA-256 指纹：' + data.caFingerprint + '，请通过独立可信渠道核对。'
            : '配对文件已导出，请在目标端独立核对 CA 指纹。';
    });
}
function changeNodeState(action: 'disable' | 'enable' | 'revoke') {
    return run(async () => {
        const node = selected.value;
        if (!node) return;
        const label = action === 'disable' ? '禁用' : action === 'enable' ? '重新启用' : '吊销';
        if (!window.confirm('确认' + label + '服务器 ' + node.name + '？')) return;
        await fleetPost(node.id, action);
        clearDetailData();
        await Promise.all([loadNodes(), loadSummary()]);
        selected.value = (await fleetNodeDetail(node.id)).data;
        health.value = (await fleetHealth(node.id)).data;
        if (selected.value.state === 'approved') {
            await loadCertificate(node.id);
        }
        notice.value = '服务器已' + label + '。';
    });
}
function deleteNode() {
    return run(async () => {
        const node = selected.value;
        if (!node || node.state !== 'revoked') return;
        if (!window.confirm('永久删除已吊销服务器记录 ' + node.name + '？此操作不可恢复。')) return;
        await fleetDelete(node.id);
        detailVisible.value = false;
        selected.value = undefined;
        clearDetailData();
        await Promise.all([loadNodes(), loadSummary(), loadGroups()]);
        notice.value = '已删除吊销服务器记录。';
    });
}
function revokeInvitation(invitation: FleetInvitation) {
    return run(async () => {
        if (!window.confirm('撤销服务器 ' + invitation.name + ' 的未使用邀请？')) return;
        await fleetRevokeInvitation(invitation.id);
        await loadInvitations();
        notice.value = '注册邀请已撤销。';
    });
}
function invitationStatus(invitation: FleetInvitation) {
    if (invitation.consumedAt) return 'consumed';
    if (invitation.revokedAt) return 'revoked';
    if (new Date(invitation.expiresAt).getTime() <= Date.now()) return 'expired';
    return 'pending';
}
function invitationLabel(invitation: FleetInvitation) {
    const status = invitationStatus(invitation);
    return status === 'consumed' ? '已使用' : status === 'revoked' ? '已撤销' : status === 'expired' ? '已过期' : '待使用';
}
function invitationTagType(invitation: FleetInvitation): 'success' | 'warning' | 'danger' | 'info' {
    const status = invitationStatus(invitation);
    return status === 'consumed' ? 'success' : status === 'pending' ? 'warning' : 'info';
}
function invitationCanRevoke(invitation: FleetInvitation) {
    return invitationStatus(invitation) === 'pending';
}
function toggleInvitations() {
    showInvitations.value = !showInvitations.value;
    if (showInvitations.value) return run(loadInvitations);
}
function refreshContainers() {
    return run(async () => {
        const node = selected.value;
        if (!node || node.state !== 'approved') return;
        containers.value = (await fleetContainers(node.id)).data || [];
    });
}
function refreshMetricSamples() {
    return run(async () => {
        if (selected.value) metricSamples.value = (await fleetMetrics(selected.value.id)).data || [];
    });
}
function containerRowKey(row: { nodeId: string; container: FleetContainer }) {
    return row.nodeId + ':' + row.container.id;
}
function refreshFleetInventory() {
    return run(async () => {
        fleetInventory.value = (await fleetContainerInventory()).data || { nodes: [], containers: [] };
        containerInventoryNextAfter.value = fleetInventory.value.nextAfter || '';
    });
}
function loadMoreFleetInventory() {
    return run(async () => {
        if (!containerInventoryNextAfter.value) return;
        const next = (await fleetContainerInventory(containerInventoryNextAfter.value)).data;
        fleetInventory.value = {
            nodes: [...fleetInventory.value.nodes, ...(next.nodes || [])],
            containers: [...fleetInventory.value.containers, ...(next.containers || [])],
        };
        containerInventoryNextAfter.value = next.nextAfter || '';
    });
}
function operateFleetContainer(row: { nodeId: string; nodeName: string; container: FleetContainer }, action: FleetAction) {
    return run(async () => {
        if (!window.confirm(row.nodeName + '\\n' + action + ' 容器 ' + row.container.id + '？')) return;
        const result = (await fleetBatchDockerAction([{ nodeId: row.nodeId, containerId: row.container.id }], action)).data || [];
        if (result[0]?.state !== 'confirmed') throw new Error('operation unconfirmed');
        fleetInventory.value = (await fleetContainerInventory()).data || { nodes: [], containers: [] };
        containerInventoryNextAfter.value = fleetInventory.value.nextAfter || '';
    });
}
function openNativeBatch() {
    if (busy.value || !selectedRows.value.some(row => row.state === 'approved')) return;
    nativeBatchResults.value = [];
    nativeBatchAction.value = 'compose.deploy';
    composeFormMode.value = true;
    composeForm.value = { name: '', file: '', env: '', forcePull: false };
    nativeBatchBody.value = '{}';
    nativeTargetNodes.value = selectedRows.value.filter(row => row.state === 'approved');
    nativeBodies.value = Object.fromEntries(nativeTargetNodes.value.map(n => [n.id, '{}']));
    composeNodeEnv.value = Object.fromEntries(nativeTargetNodes.value.map(n => [n.id, '']));
    nativePerNode.value = true;
    nativeBatchDryRun.value = true;
    nativeBatchConfirm.value = false;
    showNativeBatch.value = true;
}
function submitNativeBatch() {
    return run(async () => {
        const targets = nativeTargetNodes.value.map(node => {
            const body = !showRawNativeParams.value ? {
                name: composeForm.value.name.trim(), dirName: composeForm.value.name.trim(), from: 'edit',
                file: composeForm.value.file, env: composeNodeEnv.value[node.id] || composeForm.value.env,
                forcePull: composeForm.value.forcePull,
            } : JSON.parse(nativePerNode.value ? nativeBodies.value[node.id] : nativeBatchBody.value);
            if (!body || typeof body !== 'object' || Array.isArray(body)) throw new Error('原生参数必须为 JSON 对象');
            return { nodeId: node.id, body };
        });
        nativeBatchResults.value = (await fleetBatchNative(nativeBatchAction.value, targets, nativeBatchDryRun.value, nativeBatchConfirm.value)).data || [];
        if (!nativeBatchDryRun.value) await refreshAll();
    });
}
function reconcileNative(row: FleetBatchOperationResult) {
    return run(async () => {
        if (!row.operationId) return;
        const next = (await fleetReconcileNativeTask(row.nodeId, row.operationId)).data;
        nativeBatchResults.value = nativeBatchResults.value.map(item => item.operationId === row.operationId ? next : item);
    });
}
function openNativeTaskCenter(id: string) {
    const node = nativeTargetNodes.value.find(item => item.id === id);
    if (node) bus.emit('fleet:open-tasks', node.name);
}
async function openAgentUpgrade() {
    if (busy.value || !selectedRows.value.some(row => row.state === 'approved')) return;
    const targets=selectedRows.value.filter(row=>row.state==='approved').map(row=>({id:row.id,name:row.displayName||row.name,arch:'',platform:'—',ready:false}));
    const generation=++upgradeGeneration;
    upgradeNodes.value=targets;
    artifactGeneration++;
    artifactArch.value='';
    upgradeLoading.value=true;
    agentUpgradeVersion.value = '';
    agentUpgradeSignature.value = '';
    agentArtifact.value = undefined;
    agentUpgradeDryRun.value = true;
    agentUpgradeConfirm.value = false;
    agentUpgradeResults.value = [];
    showAgentUpgrade.value = true;
    try {
        // Bound the health fan-out. The backend independently validates all
        // node identities, signatures and architectures before any mutation.
        for(let i=0;i<targets.length;i+=4){
            const batch=await Promise.all(targets.slice(i,i+4).map(async node=>{
                try{
                    const h=(await fleetHealth(node.id)).data;
                    return {...node,arch:h.health?.arch||'',platform:h.health?.distributionName||h.health?.os||'—',
                        ready:h.nodeId===node.id&&h.connectivity==='online'&&h.health?.os==='linux'&&!!h.health.capabilities?.includes('agent-upgrade')};
                }catch{return node;}
            }));
            if(generation!==upgradeGeneration)return;
            upgradeNodes.value.splice(i,batch.length,...batch);
        }
    }finally{if(generation===upgradeGeneration)upgradeLoading.value=false;}
}
async function onAgentArtifactChange(file: { raw?: File }) {
    const token=++artifactGeneration;
    agentArtifact.value=file.raw;
    artifactArch.value='';
    agentUpgradeConfirm.value=false;
    if(!file.raw)return;
    try{
        const header=new Uint8Array(await file.raw.slice(0,20).arrayBuffer());
        if(token!==artifactGeneration||header.length!==20)return;
        if(header[0]!==0x7f||header[1]!==0x45||header[2]!==0x4c||header[3]!==0x46||header[4]!==2||header[5]!==1)return;
        const machine=header[18]+header[19]*256;
        artifactArch.value=machine===62?'amd64':machine===183?'arm64':'';
    }catch{/* invalid file; execution stays disabled */}
}
function clearAgentArtifact() {
    artifactGeneration++;
    agentArtifact.value = undefined;
    artifactArch.value='';
    agentUpgradeConfirm.value=false;
}
function submitAgentUpgrade() {
    return run(async () => {
        if (!agentArtifact.value || upgradeLoading.value || !upgradeTargets.value.length) throw new Error('no matching architecture');
        const targets = [...upgradeTargets.value];
        agentUpgradeResults.value = (await fleetBatchAgentUpgrade(
            agentArtifact.value,
            agentUpgradeVersion.value.trim(),
            agentUpgradeSignature.value.trim(),
            targets,
            agentUpgradeDryRun.value,
            agentUpgradeConfirm.value,
        )).data || [];
        if (!agentUpgradeDryRun.value) await Promise.all([loadNodes(), loadSummary()]);
    });
}
function openFileTransfer() {
    if (transferNodes.value.length < 2) return;
    fileTransfer.value = {
        sourceNodeId: transferNodes.value[0].id,
        destinationNodeId: transferNodes.value[1].id,
        sourcePath: '',
        destinationDir: '',
        overwrite: false,
        confirm: false,
        background: false,
    };
    fileTransferResult.value = undefined;
    showFileTransfer.value = true;
}
function preflightFileTransfer() {
    return run(async () => {
        fileTransferResult.value = undefined;
        fileTransferResult.value = (await fleetTransferFile({ ...fileTransfer.value, confirm: false, dryRun: true })).data;
    });
}
function executeFileTransfer() {
    return run(async () => {
        fileTransferResult.value = undefined;
        fileTransferResult.value = (await fleetTransferFile({ ...fileTransfer.value, confirm: true, dryRun: false })).data;
        notice.value = fileTransferResult.value.state === 'queued' ? '已提交后台文件传输，请在任务中心查看。' : '跨节点文件传输完成，SHA-256 校验通过。';
    });
}
function reconcileHistory(row: FleetOperation) {
    return run(async () => {
        await fleetReconcileNativeTask(row.nodeId, row.id);
        operations.value = (await fleetOperations(row.nodeId)).data || [];
    });
}
function refreshOperations() {
    return run(async () => {
        if (selected.value) operations.value = (await fleetOperations(selected.value.id)).data || [];
    });
}
function operate(container: FleetContainer, action: FleetAction) {
    return run(async () => {
        const node = selected.value;
        if (!node || node.state !== 'approved' || !containers.value.some((item) => item.id === container.id)) return;
        if (!window.confirm(node.name + '\n' + action + ' 容器 ' + container.id + '\n确认执行？')) return;
        try {
            const result = await fleetPost<{ operationId: string; state: string }>(node.id, 'docker/action', {
                id: container.id,
                action,
            });
            notice.value = '操作已确认，操作编号：' + result.data.operationId;
        } finally {
            operations.value = (await fleetOperations(node.id)).data || [];
            containers.value = (await fleetContainers(node.id)).data || [];
        }
    });
}
function stateLabel(state: string) {
    return state === 'pending' ? '待审批' : state === 'approved' ? '已启用' : state === 'disabled' ? '已禁用' : state === 'revoked' ? '已吊销' : state;
}
function stateTagType(state: string): 'success' | 'warning' | 'danger' | 'info' {
    return state === 'approved' ? 'success' : state === 'pending' ? 'warning' : state === 'revoked' ? 'danger' : 'info';
}
function connectivityLabel(state: string) {
    return state === 'online' ? '在线' : state === 'stale' ? '数据过期' : state === 'unreachable' ? '不可达' :
        state === 'unconfigured' ? '未配置' : state === 'unknown' ? '未知' : state === 'approved' ? '待探测' : stateLabel(state);
}
function connectivityTagType(state: string): 'success' | 'warning' | 'danger' | 'info' {
    return state === 'online' ? 'success' : state === 'unreachable' ? 'danger' :
        state === 'stale' || state === 'unconfigured' ? 'warning' : 'info';
}
function formatTime(value?: string) {
    if (!value) return '—';
    const date = new Date(value);
    return Number.isNaN(date.getTime()) ? '—' : date.toLocaleString();
}
function formatBytes(value?: number) {
    if (value === undefined || value === null || !Number.isFinite(value) || value < 0) return '—';
    if (value === 0) return '0 B';
    const units = ['B', 'KB', 'MB', 'GB', 'TB'];
    const index = Math.min(Math.floor(Math.log(value) / Math.log(1024)), units.length - 1);
    return (value / Math.pow(1024, index)).toFixed(index === 0 ? 0 : 1) + ' ' + units[index];
}
async function copyText(value: string) {
    try {
        await navigator.clipboard.writeText(value);
        notice.value = '已复制到剪贴板。';
    } catch {
        error.value = '复制失败，请手动选择并复制文本。';
    }
}
async function refreshAutomatically() {
    if (!autoRefresh.value || busy.value || document.hidden || selectedRows.value.length ||
        showBatch.value || showEnrollment.value || showEdit.value || showApprove.value || detailVisible.value || showInvitations.value || showAudit.value || showOperationCenter.value || showAppCenter.value || showBackupCenter.value || showImagePlatform.value || showMetricCenter.value || showRotation.value || showCertificateInventory.value || showNativeBatch.value || showAgentUpgrade.value || showFileTransfer.value || chosenContainers.value.length) return;
    busy.value = true;
    try {
        await Promise.all([loadNodes(), loadSummary(), loadGroups(), loadResources()]);
        if (error.value === '自动刷新失败，可手动刷新节点数据。') error.value = '';
    } catch {
        if (!error.value) error.value = '自动刷新失败，可手动刷新节点数据。';
    } finally {
        busy.value = false;
    }
}
function handleCenterCommand(command: string) {
    if (command === 'app') showAppCenter.value = true;
    else if (command === 'backup') openBackupCenter();
    else if (command === 'metric') showMetricCenter.value = true;
    else if (command === 'operation') showOperationCenter.value = true;
    else if (command === 'cert') showCertificateInventory.value = true;
    else if (command === 'audit') showAudit.value = true;
}
function handleOpsCommand(command: string) {
    if (command === 'native') openNativeBatch();
    else if (command === 'upgrade') openAgentUpgrade();
    else if (command === 'image') showImagePlatform.value = true;
    else if (command === 'transfer') openFileTransfer();
}
onMounted(() => {
    void refreshAllAction();
    refreshTimer = window.setInterval(() => { void refreshAutomatically(); }, 30000);
});
onUnmounted(() => { if (refreshTimer !== undefined) window.clearInterval(refreshTimer); });
</script>

<style scoped>
.native-group { margin: 12px 0; }
.native-group h4 { margin: 0 0 8px; color: var(--el-text-color-secondary); }
.native-grid { display:grid; grid-template-columns:repeat(auto-fit,minmax(120px,1fr)); gap:8px; }
.native-grid :deep(.el-button) { margin:0; width:100%; }
.fleet-page { display: flex; flex-direction: column; gap: 20px; padding: 20px; }
.page-header, .section-heading, .header-actions, .table-footer, .subsection-heading, .detail-status {
    display: flex; align-items: center; justify-content: space-between; gap: 12px;
}
.page-title { min-width: 200px; }
.page-header h2 { margin: 0 0 6px; font-size: 20px; font-weight: 600; line-height: 1.3; }
.page-header p, .helper-text { margin: 0; color: var(--el-text-color-secondary); font-size: 13px; }
.header-actions { flex-wrap: wrap; justify-content: flex-end; gap: 10px; }
.header-actions :deep(.el-button + .el-button),
.filter-bar :deep(.el-button + .el-button),
.batch-actions :deep(.el-button + .el-button),
.detail-actions :deep(.el-button + .el-button) { margin-left: 0; }
.section-card :deep(.el-card__header) { padding: 14px 20px; }
.section-card :deep(.el-card__body) { padding: 18px 20px; }
.tabs-card :deep(.el-card__body) { padding: 10px 20px 20px; }
.fleet-main-tabs :deep(.el-tabs__header) { margin-bottom: 16px; }
.fleet-main-tabs :deep(.el-tabs__item) { font-size: 14px; font-weight: 500; height: 42px; line-height: 42px; }
.tab-toolbar {
    display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between;
    gap: 12px; margin-bottom: 14px;
}
.compact-bar { margin-bottom: 0; }
.sub-table { margin-bottom: 14px; }
.section-heading > span { font-size: 15px; font-weight: 600; }
.summary-grid { display: grid; grid-template-columns: repeat(6, minmax(0, 1fr)); gap: 12px; }
.summary-card { min-width: 0; }
.summary-card :deep(.el-card__body) { padding: 12px 16px; }
.summary-hint { display: block; margin-top: 8px; color: var(--el-text-color-secondary); font-size: 12px; }
.success-text { color: var(--el-color-success); }
.warning-text { color: var(--el-color-warning); }
.danger-text { color: var(--el-color-danger); }
.filter-bar { display: flex; flex-wrap: wrap; align-items: center; gap: 10px; margin-bottom: 14px; }
.batch-toolbar {
    display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 10px;
    padding: 10px 14px; margin-bottom: 14px; border-radius: 6px;
    background: var(--el-fill-color-light); border: 1px solid var(--el-border-color-lighter);
}
.batch-actions { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; }
.search-input { width: 240px; }
.filter-select { width: 155px; }
.node-cell { display: flex; flex-direction: column; gap: 2px; }
.node-cell-main { display: inline-flex; align-items: center; gap: 6px; flex-wrap: wrap; }
.node-title { font-weight: 600; padding: 0; height: auto; }
.table-actions { display: inline-flex; align-items: center; gap: 12px; }
.table-actions :deep(.el-button) { margin-left: 0; padding: 0; height: 24px; line-height: 24px; }
.table-actions :deep(.el-dropdown) { display: inline-flex; align-items: center; line-height: 24px; }
.resource-summary-grid {
    display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 14px; margin-bottom: 18px;
}
.resource-stat-box {
    padding: 14px 16px; border-radius: 8px;
    background: var(--el-fill-color-light); border: 1px solid var(--el-border-color-lighter);
}
.muted { color: var(--el-text-color-secondary); font-size: 12px; }
.break-text { overflow-wrap: anywhere; }
.table-footer { margin-top: 16px; }
.copy-button { margin-top: 6px; }
.helper-text { margin-top: 14px; line-height: 1.6; font-size: 12px; }
.detail-content { display: flex; flex-direction: column; gap: 16px; }
.detail-status { justify-content: flex-start; flex-wrap: wrap; }
.detail-actions { display: flex; flex-wrap: wrap; gap: 8px; }
.native-entry { display: flex; flex-direction: column; gap: 10px; padding: 12px; border: 1px solid var(--el-border-color); border-radius: 6px; }
.detail-content h3 { margin: 4px 0 0; font-size: 15px; }
.approve-panel { padding: 14px; border: 1px solid var(--el-border-color); border-radius: 6px; }
.approve-panel p { color: var(--el-text-color-secondary); font-size: 13px; }
.resource-grid { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 10px; }
.resource-grid .el-card { display: flex; flex-direction: column; gap: 8px; }
.resource-grid strong { display: block; margin-top: 6px; overflow-wrap: anywhere; }
.subsection-heading { margin: 8px 0; }
@media (max-width: 1200px) {
    .summary-grid { grid-template-columns: repeat(3, minmax(0, 1fr)); }
    .resource-summary-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); }
}
@media (max-width: 768px) {
    .page-header { align-items: flex-start; flex-direction: column; }
    .header-actions { justify-content: flex-start; }
    .summary-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); }
    .resource-summary-grid { grid-template-columns: 1fr; }
    .search-input, .filter-select { width: 100%; }
    .resource-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); }
    .table-footer { align-items: flex-start; flex-direction: column; }
}
</style>
