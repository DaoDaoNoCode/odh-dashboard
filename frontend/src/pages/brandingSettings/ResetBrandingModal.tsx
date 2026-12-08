import * as React from 'react';
import ContentModal from '@odh-dashboard/ui-core/components/ContentModal';

type ResetBrandingModalProps = {
  onConfirm: () => Promise<void>;
  onClose: () => void;
};

const ResetBrandingModal: React.FC<ResetBrandingModalProps> = ({ onConfirm, onClose }) => {
  const [isResetting, setIsResetting] = React.useState(false);
  const [error, setError] = React.useState<Error>();

  const onReset = () => {
    setIsResetting(true);
    setError(undefined);
    onConfirm().catch((e) => {
      setError(e instanceof Error ? e : new Error(String(e)));
      setIsResetting(false);
    });
  };

  return (
    <ContentModal
      title="Reset to default branding?"
      titleIconVariant="warning"
      variant="small"
      onClose={onClose}
      dataTestId="branding-reset-modal"
      contents="The stored product name, About text and all logos and icons are removed. The dashboard and the MaaS portal show the default brand within a few seconds."
      error={error}
      alertTitle="Resetting the branding failed"
      buttonActions={[
        {
          label: 'Reset',
          onClick: onReset,
          variant: 'danger',
          isLoading: isResetting,
          isDisabled: isResetting,
          dataTestId: 'branding-reset-confirm',
        },
        {
          label: 'Cancel',
          onClick: onClose,
          variant: 'link',
          dataTestId: 'branding-reset-cancel',
        },
      ]}
    />
  );
};

export default ResetBrandingModal;
