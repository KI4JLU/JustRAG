import { createContext, useCallback, useContext, useState, type ReactNode } from 'react';
import { useModal, type ConfirmOptions, type PromptOptions } from '../hooks/useModal';
import { Modal } from '../components/ui/Modal';
import { LeaveTopicDialog } from '../components/topics/LeaveTopicDialog';
import type { ModalState } from '../components/ui/Modal';

type LeaveTopicProps = React.ComponentProps<typeof LeaveTopicDialog>;

interface ModalContextValue {
  modal: ModalState;
  setModal: React.Dispatch<React.SetStateAction<ModalState>>;
  showAlert: (message: string, title?: string) => Promise<void>;
  /** Resolves true on confirm. Destructive actions pass `{ tone: 'destructive', confirmLabel }`. */
  showConfirm: (message: string, title?: string, options?: ConfirmOptions) => Promise<boolean>;
  /** Resolves to the chat deletion preference, or null on cancel. */
  showLeaveTopic: (
    name: string, availability: LeaveTopicProps['availability'], chatCount: number, canKeepChats: boolean,
  ) => Promise<boolean | null>;
  /** `validate` shows its message under the field as the user types and blocks confirming. */
  showPrompt: (message: string, defaultValue?: string, title?: string, options?: PromptOptions) => Promise<string | null>;
}

const ModalContext = createContext<ModalContextValue | null>(null);

export function ModalProvider({ children }: { children: ReactNode }) {
  const modalState = useModal();
  const [leave, setLeave] = useState<LeaveTopicProps | null>(null);
  const showLeaveTopic = useCallback<ModalContextValue['showLeaveTopic']>((name, availability, chatCount, canKeepChats) =>
    new Promise(resolve => {
      setLeave({
        name, availability, chatCount, canKeepChats,
        onClose: deleteChats => {
          setLeave(null);
          resolve(deleteChats);
        },
      });
    }), []);

  return (
    <ModalContext.Provider value={{ ...modalState, showLeaveTopic }}>
      {children}
      {leave && <LeaveTopicDialog {...leave} />}
      <Modal modal={modalState.modal} setModal={modalState.setModal} />
    </ModalContext.Provider>
  );
}

export function useModalContext(): ModalContextValue {
  const ctx = useContext(ModalContext);
  if (!ctx) throw new Error('useModalContext must be used within ModalProvider');
  return ctx;
}
