import { createContext, useContext, type ReactNode } from 'react';
import { useModal, type ConfirmOptions, type PromptOptions } from '../hooks/useModal';
import { Modal } from '../components/ui/Modal';
import type { ModalState } from '../components/ui/Modal';

interface ModalContextValue {
  modal: ModalState;
  setModal: React.Dispatch<React.SetStateAction<ModalState>>;
  showAlert: (message: string, title?: string) => Promise<void>;
  /** Resolves true on confirm. Destructive actions pass `{ tone: 'destructive', confirmLabel }`. */
  showConfirm: (message: string, title?: string, options?: ConfirmOptions) => Promise<boolean>;
  /** `validate` shows its message under the field as the user types and blocks confirming. */
  showPrompt: (message: string, defaultValue?: string, title?: string, options?: PromptOptions) => Promise<string | null>;
}

const ModalContext = createContext<ModalContextValue | null>(null);

export function ModalProvider({ children }: { children: ReactNode }) {
  const modalState = useModal();

  return (
    <ModalContext.Provider value={modalState}>
      {children}
      <Modal modal={modalState.modal} setModal={modalState.setModal} />
    </ModalContext.Provider>
  );
}

export function useModalContext(): ModalContextValue {
  const ctx = useContext(ModalContext);
  if (!ctx) throw new Error('useModalContext must be used within ModalProvider');
  return ctx;
}
