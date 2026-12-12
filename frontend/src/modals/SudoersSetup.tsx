import { useState } from 'react';
import { IconShieldLock, IconX, IconAlertTriangle, IconCheck } from '@tabler/icons-react';
import { InstallSudoersRule } from '../../wailsjs/go/backend/App';
import { toastStore } from '../lib/stores/toastStore';
import './SudoersSetup.css';

interface Props {
  onClose: () => void;
}

/**
 * Предложение установить sudoers-правило, если в TUN-режиме sudo просит пароль.
 * Установка идёт через pkexec: появится системный диалог пароля (polkit).
 */
export default function SudoersSetup({ onClose }: Props) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [done, setDone] = useState(false);

  const handleInstall = async () => {
    if (busy) return;
    setBusy(true);
    setError('');
    try {
      await InstallSudoersRule();
      setDone(true);
      toastStore.show('Права настроены — подключитесь ещё раз', 5000);
    } catch (e: unknown) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="sudo-overlay" onClick={onClose}>
      <div className="sudo-modal" onClick={e => e.stopPropagation()}>
        <div className="sudo-header">
          {done ? <IconCheck size={20} stroke={2} /> : <IconShieldLock size={20} stroke={2} />}
          <span className="sudo-title">{done ? 'Права настроены' : 'Нужны права для TUN-режима'}</span>
          <button type="button" className="sudo-close" onClick={onClose} aria-label="Закрыть"><IconX size={18} /></button>
        </div>

        {done ? (
          <>
            <div className="sudo-text">
              Правило установлено. Нажмите «Подключить» ещё раз — TUN-режим заработает
              без запроса пароля.
            </div>
            <div className="sudo-actions">
              <button type="button" className="sudo-btn sudo-btn--primary" onClick={onClose}>Готово</button>
            </div>
          </>
        ) : (
          <>
            <div className="sudo-text">
              PWDTT управляет WireGuard-интерфейсом через <code>sudo</code>. Один раз нужно
              разрешить команды приложения без пароля — правило <code>/etc/sudoers.d/pwdtt</code>.
            </div>
            <div className="sudo-text sudo-text--muted">
              Сейчас откроется системный запрос пароля администратора. Пароль вводится в
              системном диалоге polkit, приложение его не видит.
            </div>

            {error && (
              <div className="sudo-error">
                <IconAlertTriangle size={16} stroke={2} />
                <span>{error}</span>
              </div>
            )}

            <div className="sudo-actions">
              <button type="button" className="sudo-btn sudo-btn--cancel" onClick={onClose} disabled={busy}>
                Отмена
              </button>
              <button type="button" className="sudo-btn sudo-btn--primary" onClick={handleInstall} disabled={busy}>
                {busy ? 'Запрос прав…' : 'Установить права'}
              </button>
            </div>

            <div className="sudo-hint">
              Без прав root можно пользоваться режимом SOCKS5 (Настройки → Сетевой режим).
            </div>
          </>
        )}
      </div>
    </div>
  );
}
