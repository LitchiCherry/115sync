import { useEffect, useRef, useState } from 'react';
import { Banner, Button, Card, Input, InputNumber, TabPane, Tabs, Tag, Typography } from '@douyinfe/semi-ui';
import { IconCheckCircleStroked, IconExternalOpen, IconRefresh, IconSync } from '@douyinfe/semi-icons';
import { api, type Pan115QRStartResult, type Pan115VerifyResult } from '../../lib/api';
import { formatBytes } from '../../lib/format';
import { notify } from '../../lib/notify';
import { openExternalUrl } from '../../lib/fnosSdk';
import { useConnectivityTest } from '../../lib/useConnectivityTest';
import type { DriverAuthState } from './CreateConnectionWizard';

const { Text } = Typography;
const OPENLIST_TOKEN_URL = 'https://api.oplist.org/';

const SECTION_STYLE: React.CSSProperties = {
  display: 'flex',
  flexDirection: 'column',
  gap: 12,
};

const FIELD_STYLE: React.CSSProperties = {
  display: 'flex',
  flexDirection: 'column',
  gap: 5,
};

const FIELD_HEADER_STYLE: React.CSSProperties = {
  display: 'flex',
  alignItems: 'center',
  justifyContent: 'space-between',
  gap: 8,
  flexWrap: 'wrap',
};

const LABEL_STYLE: React.CSSProperties = {
  fontSize: 'var(--fn-font-base)',
  fontWeight: 500,
  color: 'var(--semi-color-text-0)',
  display: 'inline-flex',
  alignItems: 'center',
  gap: 6,
};

const HINT_STYLE: React.CSSProperties = {
  fontSize: 'var(--fn-font-xs)',
  color: 'var(--semi-color-text-2)',
  lineHeight: 1.5,
};

interface Pan115AuthFieldsProps {
  state: DriverAuthState;
  onChange: (patch: Partial<DriverAuthState>) => void;
  proxyUrl?: string;
  isEdit?: boolean;
  active?: boolean;
}

export default function Pan115AuthFields({state, onChange, proxyUrl, isEdit = false, active = true}: Pan115AuthFieldsProps) {
  const onChangeRef = useRef(onChange);
  onChangeRef.current = onChange;
  // Pan115 verify + QR state
  const p115CookieMode = state.p115Tab === 'cookie';
  const { result: p115VerifyResult, testing: p115Verifying, run: runPan115Verify } = useConnectivityTest<Pan115VerifyResult>(
    active
      ? JSON.stringify([state.p115Tab, p115CookieMode && state.p115Cookie, state.p115RootFolderId, proxyUrl])
      : null,
  );
  const [p115QrSession, setP115QrSession] = useState<Pan115QRStartResult | null>(null);
  const [p115QrStarting, setP115QrStarting] = useState(false);
  const [p115QrStatus, setP115QrStatus] = useState<'idle' | 'waiting' | 'scanned' | 'confirmed' | 'expired' | 'error'>('idle');
  const [p115QrMessage, setP115QrMessage] = useState('');
  const [p115QrRemain, setP115QrRemain] = useState(0);
  const p115SidRef = useRef<string | null>(null);
  const p115QrActive = active && state.p115Tab === 'qr';
  const p115QrActiveRef = useRef(p115QrActive);
  p115QrActiveRef.current = p115QrActive;

  // Cancel any active QR sessions when unmounting
  useEffect(() => {
    return () => {
      p115QrActiveRef.current = false;
      if (p115SidRef.current) {
        void api.cancelPan115QR(p115SidRef.current).catch(() => {});
        p115SidRef.current = null;
      }

    };
  }, []);

  useEffect(() => {
    if (p115QrActive || !p115SidRef.current) return;
    void api.cancelPan115QR(p115SidRef.current).catch(() => {});
    p115SidRef.current = null;
    setP115QrSession(null);
    setP115QrStatus('idle');
  }, [p115QrActive]);

  // Poll 115 QR status while waiting/scanned
  useEffect(() => {
    if (!p115QrActive || !p115QrSession) return;
    if (p115QrStatus !== 'waiting' && p115QrStatus !== 'scanned') return;

    let cancelled = false;
    const sid = p115QrSession.session_id;

    const timer = window.setInterval(async () => {
      try {
        const res = await api.pollPan115QR(sid);
        if (cancelled || !p115QrActiveRef.current) return;
        setP115QrStatus(res.status);
        setP115QrMessage(res.message || '');
        if (res.status === 'confirmed') {
          p115SidRef.current = null;
          onChangeRef.current({
            p115AccessToken: res.access_token || '',
            p115RefreshToken: res.refresh_token || '',
            p115TokenExpiresAt: res.token_expires_at || '',
          });
          notify.success('115 开放平台扫码授权成功，Token 已自动填充');
        } else if (res.status === 'expired') {
          p115SidRef.current = null;
        }
      } catch (err) {
        if (cancelled) return;
        setP115QrStatus('error');
        setP115QrMessage(err instanceof Error ? err.message : '轮询扫码状态失败');
      }
    }, 2200);

    const countdown = window.setInterval(() => {
      setP115QrRemain((prev) => (prev > 0 ? prev - 1 : 0));
    }, 1000);

    return () => {
      cancelled = true;
      window.clearInterval(timer);
      window.clearInterval(countdown);
    };
  }, [p115QrActive, p115QrSession, p115QrStatus]);

  const handleStartPan115QR = async () => {
    const cid = state.p115ClientId.trim();
    if (!cid) {
      notify.warning('请先填写 115 开放平台 AppID (client_id)');
      return;
    }
    if (p115SidRef.current) {
      void api.cancelPan115QR(p115SidRef.current).catch(() => {});
      p115SidRef.current = null;
    }
    setP115QrStarting(true);
    setP115QrMessage('');
    try {
      const res = await api.startPan115QR({ client_id: cid, proxy_url: proxyUrl });
      if (!p115QrActiveRef.current) {
        void api.cancelPan115QR(res.session_id).catch(() => {});
        return;
      }
      p115SidRef.current = res.session_id;
      setP115QrSession(res);
      setP115QrStatus('waiting');
      setP115QrRemain(res.expires_in || 300);
      setP115QrMessage('请使用 115 App 扫描二维码');
    } catch (err) {
      setP115QrStatus('error');
      setP115QrMessage(err instanceof Error ? err.message : '生成二维码失败');
      notify.error(err instanceof Error ? err.message : '获取 115 扫码二维码失败');
    } finally {
      setP115QrStarting(false);
    }
  };

  const handleVerifyPan115 = () => runPan115Verify(
    (signal) => api.verifyPan115({
      login_mode: p115CookieMode ? 'cookie' : 'open',
      ...(p115CookieMode ? { cookie: state.p115Cookie.trim() } : {
        client_id: state.p115ClientId.trim() || undefined,
        client_secret: state.p115ClientSecret.trim() || undefined,
        access_token: state.p115AccessToken.trim() || undefined,
        refresh_token: state.p115RefreshToken.trim() || undefined,
        token_expires_at: state.p115TokenExpiresAt.trim() || undefined,
      }),
      root_folder_id: state.p115RootFolderId.trim() || undefined,
      proxy_url: proxyUrl,
    }, signal),
    (res) => {
      if (!p115CookieMode) {
        onChangeRef.current({
          p115AccessToken: res.access_token || state.p115AccessToken,
          p115RefreshToken: res.refresh_token || state.p115RefreshToken,
          p115TokenExpiresAt: res.token_expires_at || '',
        });
      }
      notify.success('115 网盘校验成功');
    },
    (err) => notify.error(err instanceof Error ? err.message : '115 网盘校验失败'),
  );

    return (
      <div style={SECTION_STYLE}>
        <div style={FIELD_HEADER_STYLE}>
          <Text size="small" type="tertiary">
            {p115CookieMode ? '使用本人 115 账号的 Cookie' : '使用 115 开放平台授权'}
          </Text>
          <Button
            size="small"
            type="primary"
            theme="light"
            icon={<IconCheckCircleStroked />}
            loading={p115Verifying}
            disabled={p115CookieMode ? !state.p115Cookie.trim() : !state.p115AccessToken.trim() && !state.p115RefreshToken.trim()}
            onClick={() => void handleVerifyPan115()}
          >
            {p115CookieMode ? '校验 Cookie 并查看容量' : '校验 Token 并查看容量'}
          </Button>
        </div>

        <Tabs
          type="card"
          activeKey={state.p115Tab}
          onChange={(k) => onChange({ p115Tab: k as DriverAuthState['p115Tab'] })}
        >
          <TabPane tab="个人 Cookie（CK）" itemKey="cookie">
            <div style={{ ...SECTION_STYLE, paddingTop: 10 }}>
              <div style={FIELD_STYLE}>
                <div style={FIELD_HEADER_STYLE}>
                  <label htmlFor="pan115-cookie" style={LABEL_STYLE}>Cookie（CK）</label>
                  {isEdit && state.p115HasCookie && (
                    <Tag size="small" color="grey" type="light">已配置</Tag>
                  )}
                </div>
                <Input
                  id="pan115-cookie"
                  mode="password"
                  className="cs-mono"
                  value={state.p115Cookie}
                  onChange={(val) => onChange({ p115Cookie: val })}
                  placeholder={state.p115HasCookie ? '留空保留已保存的 Cookie' : 'UID=…; CID=…; SEID=…'}
                  autoComplete="off"
                />
                <Text size="small" type="tertiary">
                  登录 115 网页版后，从浏览器开发者工具的网络请求头复制 Cookie。需包含 UID、CID、SEID，有 KID 时一并粘贴。
                </Text>
              </div>
            </div>
          </TabPane>
          <TabPane tab="115 App 扫码授权（PKCE）" itemKey="qr">
            <div style={{ ...SECTION_STYLE, paddingTop: 10 }}>
              <div style={FIELD_STYLE}>
                <label style={LABEL_STYLE}>115 开放平台 AppID (client_id) *</label>
                <div style={{ display: 'flex', gap: 8 }}>
                  <Input
                    className="cs-mono"
                    value={state.p115ClientId}
                    onChange={(val) => onChange({ p115ClientId: val })}
                    placeholder="填写 115 开放平台应用的 AppID"
                  />
                  <Button
                    type="primary"
                    icon={p115QrSession ? <IconRefresh /> : <IconSync />}
                    loading={p115QrStarting}
                    disabled={p115Verifying}
                    onClick={() => void handleStartPan115QR()}
                  >
                    {p115QrSession ? '刷新二维码' : '获取扫码二维码'}
                  </Button>
                </div>
              </div>

              {p115QrSession && (
                <Card bodyStyle={{ padding: 14, display: 'flex', alignItems: 'center', gap: 16 }}>
                  <img
                    src={p115QrSession.qr_code_image}
                    alt="115 扫码授权二维码"
                    style={{
                      width: 144,
                      height: 144,
                      borderRadius: 8,
                      border: '1px solid var(--semi-color-border)',
                      background: '#fff',
                      opacity: p115QrStatus === 'expired' ? 0.3 : 1,
                    }}
                  />
                  <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
                    <Tag
                      color={
                        p115QrStatus === 'confirmed'
                          ? 'green'
                          : p115QrStatus === 'scanned'
                            ? 'blue'
                            : p115QrStatus === 'expired' || p115QrStatus === 'error'
                              ? 'red'
                              : 'orange'
                      }
                    >
                      {p115QrStatus === 'confirmed'
                        ? '已授权'
                        : p115QrStatus === 'scanned'
                          ? '已扫码，等待手机确认'
                          : p115QrStatus === 'expired'
                            ? '已过期'
                            : p115QrStatus === 'error'
                              ? '出错'
                              : `等待扫码（剩余 ${p115QrRemain}s）`}
                    </Tag>
                    <Text size="small">{p115QrMessage}</Text>
                  </div>
                </Card>
              )}
            </div>
          </TabPane>

          <TabPane tab="手动填写 Token" itemKey="token">
            <div style={{ ...SECTION_STYLE, paddingTop: 10 }}>
              <div style={FIELD_HEADER_STYLE}>
                <Text size="small" type="tertiary">在 OpenList Token 页面选择 115 网盘授权，随后粘贴令牌。</Text>
                <Button
                  size="small"
                  theme="light"
                  icon={<IconExternalOpen />}
                  onClick={() => void openExternalUrl(OPENLIST_TOKEN_URL)}
                >
                  获取 Token
                </Button>
              </div>
              <div style={FIELD_STYLE}>
                <div style={FIELD_HEADER_STYLE}>
                  <label htmlFor="pan115-refresh-token" style={LABEL_STYLE}>Refresh Token</label>
                  {isEdit && state.p115HasRefreshToken && (
                    <Tag size="small" color="grey" type="light">已配置</Tag>
                  )}
                </div>
                <Input
                  id="pan115-refresh-token"
                  mode="password"
                  className="cs-mono"
                  value={state.p115RefreshToken}
                  disabled={p115Verifying}
                  onChange={(val) => onChange({ p115RefreshToken: val, p115TokenExpiresAt: '' })}
                  placeholder={state.p115HasRefreshToken ? '留空保持原有 Refresh Token' : '粘贴 115 开放平台 Refresh Token'}
                />
              </div>
              <div style={FIELD_STYLE}>
                <div style={FIELD_HEADER_STYLE}>
                  <label htmlFor="pan115-access-token" style={LABEL_STYLE}>Access Token</label>
                  {isEdit && state.p115HasAccessToken && (
                    <Tag size="small" color="grey" type="light">已配置</Tag>
                  )}
                </div>
                <Input
                  id="pan115-access-token"
                  mode="password"
                  className="cs-mono"
                  value={state.p115AccessToken}
                  disabled={p115Verifying}
                  onChange={(val) => onChange({ p115AccessToken: val, p115TokenExpiresAt: '' })}
                  placeholder={state.p115HasAccessToken ? '留空保持原有 Access Token' : '粘贴 115 开放平台 Access Token'}
                />
                <Text size="small" type="tertiary">
                  填写至少一种 Token。Refresh Token 可自动续期，仅填 Access Token 时过期后需手动更新。
                </Text>
              </div>
            </div>
          </TabPane>
        </Tabs>

        {p115VerifyResult && (
          <Banner
            type="success"
            fullMode={false}
            closeIcon={null}
            description={
              <Text size="small">
                用户 <b>{p115VerifyResult.user_name || p115VerifyResult.user_id}</b>
                {p115VerifyResult.vip_level ? ` (${p115VerifyResult.vip_level})` : ''}
                {p115VerifyResult.total_space > 0
                  ? ` · 已用 ${formatBytes(p115VerifyResult.used_space)} / ${formatBytes(p115VerifyResult.total_space)}`
                  : ''}
              </Text>
            }
          />
        )}

        <Card bodyStyle={{ padding: '12px 14px' }}>
          <div className="cs-grid-2">
            <div style={FIELD_STYLE}>
              <label style={LABEL_STYLE}>根目录 CID（默认 0）</label>
              <Input
                className="cs-mono"
                value={state.p115RootFolderId}
                onChange={(val) => onChange({ p115RootFolderId: val })}
                placeholder="0"
              />
            </div>
            <div style={FIELD_STYLE}>
              <label style={LABEL_STYLE}>分片上传并发数 (1~6)</label>
              <InputNumber
                min={1}
                max={6}
                value={state.p115UploadConcurrency}
                onChange={(v) => onChange({ p115UploadConcurrency: Number(v) || 2 })}
                style={{ width: '100%' }}
              />
            </div>
          </div>
        </Card>
      </div>
    );
}
