import { useQuery } from '@tanstack/react-query';
import { Typography } from '@douyinfe/semi-ui';
import { api, type ScanSideProgress, type SyncTaskItem, type TaskScanProgress } from '../lib/api';

import { formatTimestamp } from '../lib/format';

const { Text } = Typography;

export function isScanActive(status: string) {
  return status === 'scanning' || status === 'diffing';
}

export function useTaskScanProgress(tasks: SyncTaskItem[]) {
  return useQuery({
    queryKey: ['active-scan-progress'],
    queryFn: api.getActiveTransfers,
    enabled: tasks.some((task) => isScanActive(task.status)),
    refetchInterval: 1000,
  });
}

type ScanWait = NonNullable<ScanSideProgress['wait']>;

export function ScanWaitStatus({ wait, sampledAt }: { wait: ScanWait; sampledAt: number }) {
  const waitingSeconds = Math.max(0, Math.floor((sampledAt - Date.parse(wait.since)) / 1000));
  const remaining = wait.deadline ? Math.max(0, Math.ceil((Date.parse(wait.deadline) - sampledAt) / 1000)) : null;
  return (
    <Text size="small" type={waitingSeconds >= 10 ? 'warning' : 'tertiary'} style={{ display: 'block', overflowWrap: 'anywhere' }}>
      {wait.reason} · 已等 {waitingSeconds} 秒{remaining === null ? '' : ` · 剩余约 ${remaining} 秒`}
    </Text>
  );
}

function ScanSide({ label, side, sampledAt }: { label: string; side: ScanSideProgress; sampledAt: number }) {
  const wait = side.wait;
  const idle = side.updated_at ? Math.max(0, Math.floor((sampledAt - Date.parse(side.updated_at)) / 1000)) : 0;
  const location = side.directory || '/';
  const item = side.last_name || side.file;
  return (
    <div style={{ minWidth: 0 }}>
      <Text size="small" type="secondary">
        {label} · {side.dirs} 个目录 · {side.files} 个文件
        {side.done ? ' · 扫描完成' : side.page ? ` · ${side.phase}第 ${side.page} 页` : side.listing && !wait ? ' · 等待目录数据' : ''}
      </Text>
      <Text
        size="small"
        type="tertiary"
        className="cs-mono"
        ellipsis={{ showTooltip: true }}
        style={{ display: 'block' }}
      >
        {location}{item ? ` · ${item}` : ''}
      </Text>
      {wait && <ScanWaitStatus wait={wait} sampledAt={sampledAt} />}
      {!side.done && !wait && idle >= 15 && (
        <Text size="small" type="warning" style={{ display: 'block' }}>
          {idle} 秒无新进度 · 上方为最近读到的路径
        </Text>
      )}
    </div>
  );
}

export function TaskScanActivity({ scan, sampledAt }: { scan: TaskScanProgress; sampledAt: number }) {
  const elapsed = Math.max(0, Math.floor((sampledAt - Date.parse(scan.started_at)) / 1000));
  return (
    <div style={{ display: 'grid', gap: 4, minWidth: 0, width: '100%' }}>
      <Text size="small" type="tertiary">
        {scan.comparison_step ? `${scan.comparison_step} · 已核验 ${scan.verified_files ?? 0} 个文件` : '扫描目录'}
        {' · '}已用时 {elapsed} 秒
      </Text>
      {scan.checking_path && (
        <Text size="small" className="cs-mono" ellipsis={{ showTooltip: true }} style={{ display: 'block' }}>
          {scan.checking_path}
        </Text>
      )}
      <ScanSide label="本地" side={scan.local} sampledAt={sampledAt} />
      <ScanSide label="云端" side={scan.remote} sampledAt={sampledAt} />
    </div>
  );
}

export function TaskSyncError({ task }: { task: SyncTaskItem }) {
  if (!task.last_error || !['error', 'auth_expired'].includes(task.status)) return null;
  return (
    <div style={{ minWidth: 0, overflowWrap: 'anywhere' }}>
      <Text size="small" type="danger">{task.last_error}</Text>
      {task.enabled && task.status === 'error' && Boolean(task.next_sync_at) && (
        <Text size="small" type="tertiary" style={{ display: 'block' }}>
          计划重试时间 {formatTimestamp(task.next_sync_at ?? 0)}
        </Text>
      )}
    </div>
  );
}
