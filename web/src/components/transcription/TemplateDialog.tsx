import { Trash2 } from 'lucide-react';
import {
  Badge,
  Button,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
  Item,
  ItemContent,
  ItemDescription,
  ItemGroup,
  ItemTitle,
} from '@ki4jlu/design-system';
import { useModalContext } from '../../contexts/ModalContext';
import { useTheme } from '../../contexts/ThemeContext';
import { useToast } from '../../contexts/ToastContext';
import type { Template } from './types';

export interface TemplateDialogProps {
  open: boolean;
  templates: readonly Template[];
  selectedId: string | null;
  onSelect: (id: string) => void;
  onDelete: (id: string) => Promise<boolean>;
  onClose: () => void;
}

/**
 * The templates a summary can be written by: the built-in ones and the user's own. Choosing one
 * closes the dialog; an own one can be deleted (after a question), a built-in one cannot.
 */
export function TemplateDialog({ open, templates, selectedId, onSelect, onDelete, onClose }: TemplateDialogProps) {
  const { t } = useTheme();
  const { showConfirm } = useModalContext();
  const toast = useToast();

  const remove = async (template: Template): Promise<void> => {
    const confirmed = await showConfirm(
      t('transcriptionTemplateDeleteConfirm').replace('{name}', template.name),
      t('transcriptionTemplateDeleteTitle'),
      { tone: 'destructive', confirmLabel: t('transcriptionDelete') },
    );
    if (confirmed && !(await onDelete(template.id))) toast.error(t('transcriptionTemplateDeleteFailed'));
  };

  return (
    <Dialog open={open} onOpenChange={(next) => !next && onClose()}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t('transcriptionTemplateDialogTitle')}</DialogTitle>
          <DialogDescription>{t('transcriptionTemplateDialogHint')}</DialogDescription>
        </DialogHeader>
        <ItemGroup>
          {templates.map((template) => (
            <div key={template.id} className="flex items-center gap-2">
              <Item asChild variant={template.id === selectedId ? 'selected' : 'outline'} className="flex-1">
                {/* eslint-disable-next-line design-system/no-raw-ui-elements -- the DS Item as a button (its `asChild`) */}
                <button
                  type="button"
                  aria-pressed={template.id === selectedId}
                  onClick={() => {
                    onSelect(template.id);
                    onClose();
                  }}
                >
                  <ItemContent>
                    <ItemTitle>
                      {template.name}
                      {template.builtIn ? <Badge tone="neutral">{t('transcriptionTemplateBuiltIn')}</Badge> : null}
                    </ItemTitle>
                    <ItemDescription>{template.description}</ItemDescription>
                  </ItemContent>
                </button>
              </Item>
              {!template.builtIn && (
                <Button
                  type="button"
                  variant="ghost-destructive"
                  size="icon"
                  aria-label={t('transcriptionTemplateDelete').replace('{name}', template.name)}
                  onClick={() => void remove(template)}
                >
                  <Trash2 aria-hidden="true" className="size-4" />
                </Button>
              )}
            </div>
          ))}
        </ItemGroup>
      </DialogContent>
    </Dialog>
  );
}
