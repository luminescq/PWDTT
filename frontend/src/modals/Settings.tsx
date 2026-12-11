import { useState, useEffect, useRef, useCallback } from 'react';
import { IconSettings2, IconX, IconHeartFilled, IconBug, IconAlertTriangle, IconBrandVk } from '@tabler/icons-react';
import { settingsStore } from '../lib/store';
import type { AppSettings, VkAccountStatus, VkAuthMode } from '../lib/types';
import {
  SetAutoStart, GetAutoStart, GetVersion, GenerateReport, GetObfsAccepted, SetObfsAccepted, SetObfsMode,
  GetVkAccountStatus, GetVkAuthMode, SetVkAuthMode, StartVkAccountLogin, LogoutVkAccount,
} from '../../wailsjs/go/backend/App';
import { BrowserOpenURL, EventsOn } from '../../wailsjs/runtime/runtime';
import { logStore } from '../lib/stores/logStore';
import { toastStore } from '../lib/stores/toastStore';
import './Settings.css';

interface Props {
  onClose: () => void;
}

export default function Settings({ onClose }: Props) {
  const [settings, setSettings] = useState<AppSettings>(() => settingsStore.get());
  const [version, setVersion] = useState('...');
  const copiedTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const [showObfsModal, setShowObfsModal] = useState(false);
  const [pendingObfsMode, setPendingObfsMode] = useState<'audio' | 'video'>('audio');
  const [vkStatus, setVkStatus] = useState<VkAccountStatus | null>(null);
  const [vkMode, setVkMode] = useState<VkAuthMode>(() => settingsStore.get().vkAuthMode);
  const [vkBusy, setVkBusy] = useState(false);

  const update = useCallback(<K extends keyof AppSettings>(key: K, value: AppSettings[K]) => {
    setSettings(s => {
      const next = { ...s, [key]: value };
      settingsStore.save(next);
      return next;
    });
  }, []);

  useEffect(() => {
    return () => { if (copiedTimerRef.current) clearTimeout(copiedTimerRef.current); };
  }, []);

  useEffect(() => {
    GetAutoStart().then(v => {
      if (v !== settings.autoStart) update('autoStart', v);
    }).catch(() => { toastStore.show('Не удалось загрузить настройки', 3000); });
    GetObfsAccepted().then(v => {
      update('obfsAccepted', v);
    }).catch(() => {});
    GetVersion().then(setVersion).catch(() => {});
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  useEffect(() => {
    const refreshVk = () => {
      GetVkAccountStatus().then(s => {
        const mode = s.mode as VkAuthMode;
        setVkStatus({ ...s, mode });
        setVkMode(mode);
        update('vkAuthMode', mode);
      }).catch(() => {});
    };
    refreshVk();
    GetVkAuthMode().then(m => {
      setVkMode(m as VkAuthMode);
      update('vkAuthMode', m as VkAuthMode);
    }).catch(() => {});
    const off = EventsOn('vk_auth_state', refreshVk);
    return () => off();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const handleReport = async () => {
    const logs = logStore.getAll();
    const report = await GenerateReport(logs.map(e => ({
      level: e.level,
      message: e.message,
      time: e.time,
      count: e.count,
    })));
    const mode = settings.obfsMode || 'audio';
    const accepted = settings.obfsAccepted ? 'да' : 'нет';
    const transport = settings.turnTcp ? 'TCP' : 'UDP';
    const full = report + `\n## Settings\n- Obfuscation: ${mode}\n- Obfs accepted: ${accepted}\n- Transport: ${transport}\n`;
    await navigator.clipboard.writeText(full);
    setCopiedReport(true);
    if (copiedTimerRef.current) clearTimeout(copiedTimerRef.current);
    copiedTimerRef.current = setTimeout(() => setCopiedReport(false), 2000);
  };

  const [copiedReport, setCopiedReport] = useState(false);

  const handleObfsClick = async (mode: 'audio' | 'video') => {
    if (settings.obfsAccepted) {
      update('obfsMode', mode);
      await SetObfsMode(mode);
    } else {
      setPendingObfsMode(mode);
      setShowObfsModal(true);
    }
  };

  const handleVkLogin = async () => {
    if (vkBusy) return;
    setVkBusy(true);
    try {
      await StartVkAccountLogin();
      // Окно уйдёт на страницу входа VK; после входа приложение перезагрузится.
    } catch (e: unknown) {
      setVkBusy(false);
      const msg = e instanceof Error ? e.message : String(e);
      toastStore.show(msg, 5000);
    }
  };

  const handleVkLogout = async () => {
    try {
      await LogoutVkAccount();
      const status = await GetVkAccountStatus();
      setVkStatus({ ...status, mode: status.mode as VkAuthMode });
      toastStore.show('Вход в аккаунт ВК удалён', 3000);
    } catch (e: unknown) {
      const msg = e instanceof Error ? e.message : String(e);
      toastStore.show(msg, 5000);
    }
  };

  const handleVkMode = async (mode: VkAuthMode) => {
    setVkMode(mode);
    update('vkAuthMode', mode);
    try {
      await SetVkAuthMode(mode);
      if (mode !== 'account' && vkStatus?.authorized) {
        toastStore.show('Анонимный режим VK отключён сервисом — используйте «Аккаунт»', 4000);
      }
    } catch {
      toastStore.show('Не удалось сохранить режим VK', 3000);
    }
  };

  const handleObfsAccept = async () => {
    try {
      await SetObfsAccepted(true);
      await SetObfsMode(pendingObfsMode);
      update('obfsAccepted', true);
      update('obfsMode', pendingObfsMode);
      setShowObfsModal(false);
    } catch (e) {
      toastStore.show('Не удалось сохранить настройки', 3000);
    }
  };

  return (
    <>
      <div className="st-overlay" onClick={onClose}>
        <div className="st-modal" onClick={e => e.stopPropagation()}>
          <div className="st-header">
            <IconSettings2 stroke={2} size={20} />
            <span className="st-title">Настройки</span>
            <button type="button" className="st-close" onClick={onClose} aria-label="Закрыть"><IconX size={18} /></button>
          </div>

          <div className="st-row">
            <span>Запускать при старте</span>
            <button type="button" className={`st-toggle st-toggle--${settings.autoStart ? 'on' : 'off'}`} aria-label={settings.autoStart ? 'Отключить автозапуск' : 'Включить автозапуск'} onClick={() => {
              const next = !settings.autoStart;
              update('autoStart', next);
              SetAutoStart(next);
            }} />
          </div>

          <div className="st-row">
            <span>Режим обфускации {!settings.obfsAccepted && <span className="st-badge">только latest</span>}</span>
            <div className="st-segment">
              <button type="button" className={`st-seg-btn${settings.obfsMode === 'audio' ? ' st-seg-btn--active' : ''}`} onClick={() => handleObfsClick('audio')}>Audio</button>
              <button type="button" className={`st-seg-btn${settings.obfsMode === 'video' ? ' st-seg-btn--active' : ''}`} onClick={() => handleObfsClick('video')}>Video</button>
            </div>
          </div>

          <div className="st-row">
            <span>Транспорт TURN</span>
            <div className="st-segment">
              <button type="button" className={`st-seg-btn${!settings.turnTcp ? ' st-seg-btn--active' : ''}`} onClick={() => update('turnTcp', false)}>UDP</button>
              <button type="button" className={`st-seg-btn${settings.turnTcp ? ' st-seg-btn--active' : ''}`} onClick={() => update('turnTcp', true)}>TCP</button>
            </div>
          </div>

          <div className="st-row">
            <span>Сетевой режим</span>
            <div className="st-segment">
              <button type="button" className={`st-seg-btn${settings.inboundMode !== 'socks' ? ' st-seg-btn--active' : ''}`} onClick={() => update('inboundMode', 'wg')}>TUN</button>
              <button type="button" className={`st-seg-btn${settings.inboundMode === 'socks' ? ' st-seg-btn--active' : ''}`} onClick={() => update('inboundMode', 'socks')}>SOCKS5</button>
            </div>
          </div>

          {settings.inboundMode === 'socks' && (
            <>
              <div className="st-row">
                <span>Адрес SOCKS5</span>
                <input
                  className="st-input"
                  value={settings.socksListen}
                  onChange={e => update('socksListen', e.target.value)}
                  spellCheck={false}
                  placeholder="127.0.0.1:1080"
                  aria-label="Адрес локального SOCKS5"
                />
              </div>
              <div className="st-row">
                <span>Логин</span>
                <input
                  className="st-input"
                  value={settings.socksUser}
                  onChange={e => update('socksUser', e.target.value)}
                  spellCheck={false}
                  autoComplete="off"
                  placeholder="необязательно"
                  aria-label="Логин SOCKS5"
                />
              </div>
              <div className="st-row">
                <span>Пароль</span>
                <input
                  className="st-input"
                  type="password"
                  value={settings.socksPass}
                  onChange={e => update('socksPass', e.target.value)}
                  autoComplete="new-password"
                  placeholder="необязательно"
                  aria-label="Пароль SOCKS5"
                />
              </div>
              <div className="st-vk-hint">
                SOCKS5 работает без TUN. Подключите нужное приложение к SOCKS5-прокси по адресу выше.
                {(settings.socksUser || settings.socksPass) && ' Прокси попросит логин и пароль.'}
              </div>
            </>
          )}

          <div className="st-row st-row--vk">
            <span className="st-vk-label"><IconBrandVk size={16} stroke={2} /> Аккаунт ВКонтакте</span>
            {vkStatus?.authorized ? (
              <div className="st-vk-account">
                <span className="st-vk-name" title={vkStatus.name || vkStatus.userId?.toString() || ''}>
                  {vkStatus.name || `id ${vkStatus.userId ?? ''}`}
                </span>
                <button type="button" className="st-vk-btn" onClick={handleVkLogout}>Выйти</button>
              </div>
            ) : (
              <button type="button" className="st-vk-btn st-vk-btn--primary" onClick={handleVkLogin} disabled={vkBusy}>
                {vkBusy ? 'Открываем…' : 'Войти'}
              </button>
            )}
          </div>

          <div className="st-row">
            <span>Режим VK</span>
            <div className="st-segment">
              <button type="button" className={`st-seg-btn${vkMode === 'account' ? ' st-seg-btn--active' : ''}`} onClick={() => handleVkMode('account')}>Аккаунт</button>
              <button type="button" className={`st-seg-btn${vkMode !== 'account' ? ' st-seg-btn--active' : ''}`} onClick={() => handleVkMode('vkcalls')}>Анонимный</button>
            </div>
          </div>


          {vkMode === 'account' && !vkStatus?.authorized && (
            <div className="st-vk-hint">
              С декабря 2026 VK отключил анонимные звонки. Войдите в аккаунт — приложение сохранит токен
              и будет брать TURN-креды от вашего имени. Квота VK — 10 relay на одну ссылку,
              поэтому по умолчанию 8 потоков (2 в запасе на переподключения).
            </div>
          )}
          {vkMode !== 'account' && (
            <div className="st-vk-hint st-vk-hint--warn">
              Анонимный вход VK отключил — этот режим оставлен как резервный и обычно не работает.
            </div>
          )}

          <div className="st-info">
            <div className="st-info-name">PWDTT</div>
            <div className="st-info-ver">v{version}</div>
          </div>

          <div className="st-actions">
            <button type="button" className={`st-action${copiedReport ? ' st-action--copied' : ''}`} onClick={handleReport}>
              <IconBug size={14} />
              {copiedReport ? 'Скопировано!' : 'Отчёт'}
            </button>
          </div>

          <button type="button" className="st-donate" onClick={() => BrowserOpenURL('https://pay.cloudtips.ru/p/1ea077ba')}>
            <IconHeartFilled size={16} />
            Поддержать проект
          </button>
        </div>
      </div>

      {showObfsModal && (
        <div className="st-overlay" onClick={() => setShowObfsModal(false)}>
          <div className="st-modal st-obfs-modal" onClick={e => e.stopPropagation()}>
            <div className="st-obfs-icon">
              <IconAlertTriangle size={32} />
            </div>
            <div className="st-obfs-title">Режим обфускации</div>
            <div className="st-obfs-text">
              Обфускация поддерживается только на последней версии сервера WDTT.
              При использовании на старых серверах соединение может не состояться.
              Если вы не уверены в совместимости, рекомендуется использовать режим "Audio".
            </div>
            <div className="st-obfs-text st-obfs-disclaimer">
              Разработчик не несёт ответственности за проблемы при использовании на несовместимых серверах.
            </div>
            <div className="st-obfs-actions">
              <button type="button" className="st-obfs-btn st-obfs-btn--cancel" onClick={() => setShowObfsModal(false)}>Отмена</button>
              <button type="button" className="st-obfs-btn st-obfs-btn--accept" onClick={handleObfsAccept}>Принимаю</button>
            </div>
          </div>
        </div>
      )}
    </>
  );
}
