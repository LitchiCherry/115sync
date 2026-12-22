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

function ScanSide({ label, side }: { label: string; side: ScanSideProgress }) {
  return (
    <div className="cs-task-scan-group">
      <section className="cs-task-scan-side" aria-label={label}>
        <Text strong size="small">{label}</Text>
        <Text size="small" type="secondary">{side.dirs.toLocaleString()} 个目录</Text>
        <Text size="small" type="secondary">{side.files.toLocaleString()} 个文件</Text>
      </section>
      <div className="cs-task-scan-status">
        <span className={side.done ? 'is-done' : 'is-scanning'}>{side.done ? '扫描完成' : '扫描中'}</span>
        {side.done && side.finished_at ? (
          <time dateTime={side.finished_at}>{formatTimestamp(Date.parse(side.finished_at))}</time>
        ) : <span>{side.done ? '—' : '...'}</span>}
      </div>
    </div>
  );
}

export function TaskScanActivity({
  scan, mode, status = scan?.comparison_step ? 'diffing' : 'scanning', transfer,
}: {
  scan?: TaskScanProgress;
  mode?: SyncTaskItem['mode'];
  status?: string;
  transfer?: { done: number; total: number };
}) {
  const current = status === 'running' ? 2 : status === 'diffing' ? 1 : 0;
  const total = current === 1 ? scan?.verification_total : current === 2 ? transfer?.total : undefined;
  const done = current === 1 ? scan?.verified_files : current === 2 ? transfer?.done : undefined;
  const percent = total && done !== undefined ? Math.min(100, Math.floor(done / total * 100)) : undefined;

  const download = mode === 'mirror_download' || mode === 'download_only';
  const upload = mode === 'mirror_upload' || mode === 'upload_only';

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
          <ScanSide label={upload || download ? "源目录" : "本地目录"} side={download ? scan.remote : scan.local} />
          <ScanSide label={upload || download ? "目标目录" : "115 云端目录"} side={download ? scan.local : scan.remote} />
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
