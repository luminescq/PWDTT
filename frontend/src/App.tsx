import { useEffect, useState, useRef } from 'react';
import { BrowserRouter, Routes, Route } from 'react-router-dom';
import Layout from './components/Layout';
import Connect from './pages/Connect';
import Logs from './pages/Logs';
import Toast from './components/Toast';
import UpdateModal from './modals/UpdateModal';
import SudoersSetup from './modals/SudoersSetup';
import { wdttLinkStore, parseWdttUrl } from './lib/utils/wdttLink';
import { toastStore } from './lib/stores/toastStore';
import { logStore } from './lib/stores/logStore';
import { tunnelStore } from './lib/stores/tunnelStore';
import type { LogLevel } from './lib/stores/logStore';
import { EventsOn } from '../wailsjs/runtime/runtime';
import { CheckUpdate, ConsumeVkAuthNotice } from '../wailsjs/go/backend/App';

function useWdttPaste() {
  useEffect(() => {
    const handler = (e: ClipboardEvent) => {
      const text = e.clipboardData?.getData('text') ?? '';
      const trimmed = text.trim();
      if (!trimmed.startsWith('qwdtt://') && !trimmed.startsWith('wdtt://')) return;
      const tag = (document.activeElement as HTMLElement)?.tagName;
      if (tag === 'INPUT' || tag === 'TEXTAREA') return;
      e.preventDefault();
      const link = parseWdttUrl(text.trim());
      if (!link) { toastStore.show('Неверный формат ссылки'); return; }
      wdttLinkStore.set(link);
    };
    document.addEventListener('paste', handler);
    document.body.tabIndex = 0;
    return () => document.removeEventListener('paste', handler);
  }, []);
}

// Сообщение о результате входа в аккаунт ВК приходит после перезагрузки окна.
function useVkAuthNotice() {
  useEffect(() => {
    ConsumeVkAuthNotice().then(notice => {
      if (notice) toastStore.show(notice, 6000);
    }).catch(() => {});
  }, []);
}

function useWailsEvents() {
  useEffect(() => {
    const offs = [
      EventsOn('log', (level: unknown, msg: unknown) => {
        logStore.push((level as LogLevel) ?? 'INFO', String(msg ?? ''));
      }),
      EventsOn('error', (msg: unknown) => {
        const s = String(msg ?? '');
        logStore.push('ERROR', s);
        // Длинные ошибки (например, про анонимный режим VK) читаются дольше.
        toastStore.show(s, s.length > 140 ? 9000 : 5000);
      }),
      EventsOn('state_changed', (status: unknown) => {
        const s = String(status ?? '');
        if (s === 'connected' || s === 'running') { tunnelStore.set('connected'); logStore.push('INFO', '✓ Туннель активен'); }
        else if (s === 'connecting') { tunnelStore.set('connecting'); logStore.clear(); logStore.push('INFO', '⟳ Подключение...'); }
        else if (s === 'stopped' || s === 'error' || s === 'disconnected') { tunnelStore.set('idle'); logStore.push('INFO', '— Отключено'); }
      }),
      EventsOn('event', (name: unknown) => {
        if (name === 'wg_config') tunnelStore.set('connected');
      }),
    ];
    return () => offs.forEach(off => off());
  }, []);
}

// Интервал повторной проверки: 5 минут
const RETRY_MS = 5 * 60 * 1000;

function useUpdateChecker() {
  const [updateInfo, setUpdateInfo] = useState<{ version: string; body: string; url: string } | null>(null);
  const timerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  useEffect(() => {
    const check = () => {
      CheckUpdate().then(info => {
        if (info.available) {
          setUpdateInfo({ version: info.version, body: info.body, url: info.url });
        }
      }).catch(() => {
        timerRef.current = setTimeout(check, RETRY_MS);
      });
    };
    check();
    return () => { if (timerRef.current) clearTimeout(timerRef.current); };
  }, []);

  return { updateInfo, closeUpdate: () => setUpdateInfo(null) };
}

export default function App() {
  useWailsEvents();
  useVkAuthNotice();
  useWdttPaste();
  const { updateInfo, closeUpdate } = useUpdateChecker();
  const [sudoersOpen, setSudoersOpen] = useState(false);

  // В TUN-режиме без sudoers-правила бэкенд предлагает установить права.
  useEffect(() => {
    const off = EventsOn('sudoers_required', () => setSudoersOpen(true));
    return () => off();
  }, []);

  return (
    <BrowserRouter>
      <Routes>
        <Route element={<Layout />}>
          <Route path="/" element={<Connect />} />
          <Route path="/logs" element={<Logs />} />
        </Route>
      </Routes>
      <Toast />
      {sudoersOpen && <SudoersSetup onClose={() => setSudoersOpen(false)} />}
      {updateInfo && (
        <UpdateModal
          version={updateInfo.version}
          body={updateInfo.body}
          url={updateInfo.url}
          onClose={closeUpdate}
        />
      )}
    </BrowserRouter>
  );
}
