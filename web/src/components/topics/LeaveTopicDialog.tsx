import { useId, useState } from 'react';
import {
  AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription,
  AlertDialogFooter, AlertDialogHeader, AlertDialogTitle, Checkbox, Item, ItemContent, ItemDescription, ItemMedia, Label,
} from '@ki4jlu/design-system';
import { useTheme } from '../../contexts/ThemeContext';

interface LeaveTopicDialogProps {
  name: string;
  availability: 'public' | 'staged' | 'private';
  chatCount: number;
  /** Whether the chats may stay (a published public topic); otherwise leaving deletes them. */
  canKeepChats: boolean;
  onClose: (deleteChats: boolean | null) => void;
}

const returnText = { public: 'leaveTopicPublic', staged: 'leaveTopicStaged', private: 'leaveTopicPrivate' };

export function LeaveTopicDialog({ name, availability, chatCount, canKeepChats, onClose }: LeaveTopicDialogProps) {
  const { t, language } = useTheme();
  const id = useId();
  const [deleteChats, setDeleteChats] = useState(false);

  return (
    <AlertDialog open onOpenChange={open => { if (!open) onClose(null); }}>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>{t('leaveTopicTitle').replace('{name}', name)}</AlertDialogTitle>
          <AlertDialogDescription asChild>
            <div>
              <p>{t('leaveTopicAccess')}</p>
              <p>{t(returnText[availability])}</p>
            </div>
          </AlertDialogDescription>
        </AlertDialogHeader>
        {chatCount === 0 && <p className="text-sm text-on-surface-variant">{t('leaveTopicNoChats')}</p>}
        {chatCount > 0 && !canKeepChats && (
          <p className="text-sm text-on-surface-variant">
            {chatCount === 1
              ? t('leaveTopicDeletesOneChat')
              : t('leaveTopicDeletesChats').replace('{n}', chatCount.toLocaleString(language))}
          </p>
        )}
        {chatCount > 0 && canKeepChats && (
          <Item variant="muted">
            <ItemMedia>
              <Checkbox
                id={id}
                checked={deleteChats}
                onCheckedChange={value => setDeleteChats(value === true)}
                aria-describedby={`${id}-hint`}
              />
            </ItemMedia>
            <ItemContent>
              <Label htmlFor={id}>
                {chatCount === 1
                  ? t('leaveTopicDeleteOneChat')
                  : t('leaveTopicDeleteChats').replace('{n}', chatCount.toLocaleString(language))}
              </Label>
              <ItemDescription id={`${id}-hint`} className="line-clamp-none">{t('leaveTopicKeepChats')}</ItemDescription>
            </ItemContent>
          </Item>
        )}
        <AlertDialogFooter>
          <AlertDialogCancel>{t('cancel')}</AlertDialogCancel>
          <AlertDialogAction
            variant="destructive"
            onClick={event => {
              event.preventDefault();
              onClose(canKeepChats ? deleteChats : chatCount > 0);
            }}
          >
            {t('leaveTopic')}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
}
