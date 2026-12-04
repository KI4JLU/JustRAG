import { useState, useCallback } from 'react';
import type { ModalState } from '../components/ui/Modal';

/** A prompt's check: the message for an unusable value (shown under the field as typed), else null. */
export interface PromptOptions {
  validate?: (value: string) => string | null;
}

/** How a confirmation reads: its button label, and whether the action is destructive. */
export interface ConfirmOptions {
  confirmLabel?: string;
  tone?: 'default' | 'destructive';
}

export function useModal() {
  const [modal, setModal] = useState<ModalState>({
    show: false,
    type: 'alert',
    title: '',
    message: '',
    value: '',
    onConfirm: () => { },
    onCancel: () => { }
  });

  const showAlert = useCallback((message: string, title = 'Hinweis') => {
    return new Promise<void>((resolve) => {
      setModal({
        show: true,
        type: 'alert',
        title,
        message,
        onConfirm: () => {
          setModal(m => ({ ...m, show: false }));
          resolve();
        },
        onCancel: () => {
          setModal(m => ({ ...m, show: false }));
          resolve();
        }
      });
    });
  }, []);

  const showConfirm = useCallback((message: string, title = 'Bestätigen', options: ConfirmOptions = {}) => {
    return new Promise<boolean>((resolve) => {
      setModal({
        show: true,
        type: 'confirm',
        title,
        message,
        confirmLabel: options.confirmLabel,
        tone: options.tone,
        onConfirm: () => {
          setModal(m => ({ ...m, show: false }));
          resolve(true);
        },
        onCancel: () => {
          setModal(m => ({ ...m, show: false }));
          resolve(false);
        }
      });
    });
  }, []);

  const showPrompt = useCallback((message: string, defaultValue = '', title = 'Eingabe', options: PromptOptions = {}) => {
    return new Promise<string | null>((resolve) => {
      setModal({
        show: true,
        type: 'prompt',
        title,
        message,
        value: defaultValue,
        validate: options.validate,
        onConfirm: (val) => {
          setModal(m => ({ ...m, show: false }));
          resolve(val || '');
        },
        onCancel: () => {
          setModal(m => ({ ...m, show: false }));
          resolve(null);
        }
      });
    });
  }, []);

  return { modal, setModal, showAlert, showConfirm, showPrompt };
}
