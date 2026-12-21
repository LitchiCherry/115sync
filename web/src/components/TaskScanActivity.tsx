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
    enabled: tasks.some((task) => isScanActive(task.status) || task.status === 'running'),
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
  return (
    <div className="cs-task-scan-side">
      <Text strong size="small">{label}</Text>
      <Text size="small" type="secondary">{side.dirs.toLocaleString()} 个目录</Text>
      <Text size="small" type="secondary">{side.files.toLocaleString()} 个文件</Text>
      {wait && <ScanWaitStatus wait={wait} sampledAt={sampledAt} />}
      {!side.done && !wait && idle >= 15 && (
        <Text size="small" type="warning" style={{ display: 'block' }}>
          {idle} 秒无新进度
        </Text>
      )}
    </div>
  );
}

export function TaskScanActivity({
  scan, sampledAt, status = scan?.comparison_step ? 'diffing' : 'scanning', transfer,
}: {
  scan?: TaskScanProgress;
  sampledAt: number;
  status?: string;
  transfer?: { done: number; total: number };
}) {
  const current = status === 'running' ? 2 : status === 'diffing' ? 1 : 0;
  const total = current === 1 ? scan?.verification_total : current === 2 ? transfer?.total : undefined;
  const done = current === 1 ? scan?.verified_files : current === 2 ? transfer?.done : undefined;
  const percent = total && done !== undefined ? Math.min(100, Math.floor(done / total * 100)) : undefined;

  return (
    <div className="cs-task-milestones">
      <ol className="cs-task-steps" aria-label="本轮同步阶段">
        {['扫描', '比对核验', '同步'].map((label, index) => {
          const active = current === index;
          return (
            <li key={label} className={index < current ? 'is-complete' : active ? 'is-current' : ''} aria-current={active ? 'step' : undefined}>
              <strong>{label}{active && percent !== undefined ? ` · ${percent}%` : ''}</strong>
              <span className="cs-task-step-mark" aria-label={index < current ? '已完成' : undefined}>{index < current ? '✓' : index + 1}</span>
              {active && done !== undefined && (
                <Text size="small" type="secondary">
                  {total ? `${done.toLocaleString()} / ${total.toLocaleString()} 个文件` : `已核验 ${done.toLocaleString()} 个文件`}
                </Text>
              )}
            </li>
          );
        })}
      </ol>
      {scan && (
        <div className="cs-task-scan-sides">
          <ScanSide label="本地目录" side={scan.local} sampledAt={sampledAt} />
          <ScanSide label="115 云端目录" side={scan.remote} sampledAt={sampledAt} />
        </div>
      )}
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
