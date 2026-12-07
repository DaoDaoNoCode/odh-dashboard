import * as React from 'react';
import {
  ActionGroup,
  Alert,
  AlertActionLink,
  Button,
  Content,
  Form,
  FormGroup,
  FormHelperText,
  Grid,
  GridItem,
  HelperText,
  HelperTextItem,
  Stack,
  StackItem,
  TextArea,
  TextInput,
  Timestamp,
} from '@patternfly/react-core';
import { PRODUCT_IDENTITY_NAME } from '@odh-dashboard/ui-core/utilities/branding';
import FormSection from '#~/components/pf-overrides/FormSection';
import {
  BrandingApiError,
  resetBrandingSettings,
  saveBrandingSettings,
} from '#~/services/brandingSettingsService';
import {
  BRANDING_ABOUT_MAX_LENGTH,
  BRANDING_DARK_LOGO_FALLBACK,
  BRANDING_FILE_MAX_BYTES,
  BRANDING_CHECK_STOPPED_DETAIL,
  BRANDING_CHECK_STOPPED_MESSAGE,
  BRANDING_INVALID_HINT,
  BRANDING_INVALID_MESSAGE,
  BRANDING_LIVE_DETAIL,
  BRANDING_LIVE_MESSAGE,
  BRANDING_LOADING_DETAIL,
  BRANDING_LOADING_MESSAGE,
  BRANDING_RESET_MESSAGE,
  BRANDING_STORED_DETAIL,
  BRANDING_STORED_MESSAGE,
  BRANDING_SLOT_INFO,
  BRANDING_SLOTS,
} from './const';
import { BrandingFormErrors, BrandingFormValues, BrandingSettings, BrandingSlot } from './types';
import {
  BRANDING_FIELD_ORDER,
  buildBrandingFormData,
  getAboutTextLength,
  getBrandingFieldElementId,
  getInitialFormValues,
  hasAnyBrandValue,
  hasStoredBrand,
  hasStoredData,
  isBrandingFormDirty,
  parseBrandingServerError,
  validateBrandingForm,
} from './utils';
import useBrandingImageUrls from './hooks/useBrandingImageUrls';
import BrandingFileField from './BrandingFileField';
import ResetBrandingModal from './ResetBrandingModal';

type BrandingSettingsFormProps = {
  /** The latest stored settings from the last successful GET. */
  stored: BrandingSettings;
  /** The last refresh failed; the form keeps the previous values while polling retries. */
  refreshFailed: boolean;
  /** Polling stopped after several tries without a settled status. */
  checkStopped: boolean;
  onRetryCheck: () => void;
  /** A reset succeeded and no brand is stored yet; the page says when the default returns. */
  showResetNotice: boolean;
  onSaved: (settings: BrandingSettings) => void;
  onReload: () => void;
  onReset: () => void;
};

const fileHelperText = (slot: BrandingSlot): string =>
  `${BRANDING_SLOT_INFO[slot].extensions.map((e) => e.toUpperCase()).join(', ')}, up to ${
    BRANDING_FILE_MAX_BYTES / 1024
  } KiB.`;

const BrandingStatusAlert: React.FC<{
  stored: BrandingSettings;
  checkStopped: boolean;
  onRetryCheck: () => void;
}> = ({ stored, checkStopped, onRetryCheck }) => {
  if (checkStopped) {
    return (
      <Alert
        variant="warning"
        isInline
        isLiveRegion
        title={BRANDING_CHECK_STOPPED_MESSAGE}
        data-testid="branding-status-unknown"
        actionLinks={
          <AlertActionLink onClick={onRetryCheck} data-testid="branding-check-retry">
            Check again
          </AlertActionLink>
        }
      >
        {BRANDING_CHECK_STOPPED_DETAIL}
      </Alert>
    );
  }
  switch (stored.status.state) {
    case 'Loading':
      return (
        <Alert
          variant="info"
          isInline
          isLiveRegion
          title={BRANDING_LOADING_MESSAGE}
          data-testid="branding-status-loading"
        >
          {BRANDING_LOADING_DETAIL}
        </Alert>
      );
    case 'Stored':
      return (
        <Alert
          variant="info"
          isInline
          isLiveRegion
          title={BRANDING_STORED_MESSAGE}
          data-testid="branding-status-stored"
        >
          {BRANDING_STORED_DETAIL}
        </Alert>
      );
    case 'Live':
      return (
        <Alert
          variant="success"
          isInline
          isLiveRegion
          title={BRANDING_LIVE_MESSAGE}
          data-testid="branding-status-live"
        >
          {BRANDING_LIVE_DETAIL}
        </Alert>
      );
    case 'Invalid':
      return (
        <Alert
          variant="danger"
          isInline
          isLiveRegion
          title={BRANDING_INVALID_MESSAGE}
          data-testid="branding-status-invalid"
        >
          {stored.status.message}
        </Alert>
      );
    default:
      return null;
  }
};

const BrandingSettingsForm: React.FC<BrandingSettingsFormProps> = ({
  stored,
  refreshFailed,
  checkStopped,
  onRetryCheck,
  showResetNotice,
  onSaved,
  onReload,
  onReset,
}) => {
  // The stored values the edits are based on; `stored` may move ahead when another admin saves.
  const [base, setBase] = React.useState(stored);
  const [values, setValues] = React.useState<BrandingFormValues>(() =>
    getInitialFormValues(stored),
  );
  const [isSaving, setIsSaving] = React.useState(false);
  const [saveError, setSaveError] = React.useState<BrandingApiError>();
  // A save refusal on the field it names; it stays until that field changes.
  const [serverErrors, setServerErrors] = React.useState<BrandingFormErrors>({});
  const [focusField, setFocusField] = React.useState<keyof BrandingFormErrors>();
  const [isResetOpen, setIsResetOpen] = React.useState(false);

  const isReadOnly = stored.managedExternally;
  const clientErrors = React.useMemo(() => validateBrandingForm(values, base), [values, base]);
  const hasErrors = Object.keys(clientErrors).length > 0;
  const errors: BrandingFormErrors = { ...serverErrors, ...clientErrors };
  const savedErrorMessage = saveError ? parseBrandingServerError(saveError.message).message : '';

  React.useEffect(() => {
    if (!focusField) {
      return;
    }
    const target = document.getElementById(
      getBrandingFieldElementId(focusField) ?? 'branding-save-error',
    );
    target?.scrollIntoView({ block: 'center' });
    target?.focus({ preventScroll: true });
    setFocusField(undefined);
  }, [focusField]);

  const dropServerErrors = (...fields: (keyof BrandingFormErrors)[]) =>
    setServerErrors((prev) => {
      if (!fields.some((field) => prev[field])) {
        return prev;
      }
      const next = { ...prev };
      fields.forEach((field) => delete next[field]);
      return next;
    });
  const isDirty = isBrandingFormDirty(values, base);
  const changedElsewhere = stored.resourceVersion !== base.resourceVersion;
  if (changedElsewhere && !isDirty && !isSaving) {
    // No edits to keep: show the new stored values, as a remount would.
    setBase(stored);
    setValues(getInitialFormValues(stored));
  }
  const urls = useBrandingImageUrls(values.files, values.removed, base);

  const setText = (field: 'productName' | 'portalName' | 'aboutText', value: string) => {
    dropServerErrors(field);
    setValues((prev) => ({ ...prev, [field]: value }));
  };

  const selectFile = (slot: BrandingSlot, file: File) => {
    dropServerErrors(slot, 'total');
    setValues((prev) => ({
      ...prev,
      files: { ...prev.files, [slot]: file },
      removed: prev.removed.filter((s) => s !== slot),
    }));
  };

  const clearFile = (slot: BrandingSlot) => {
    dropServerErrors(slot, 'total');
    setValues((prev) => {
      const { [slot]: dropped, ...files } = prev.files;
      // Dropping a just-selected upload reverts to the saved asset; dropping the saved asset marks the slot removed.
      if (dropped) {
        return { ...prev, files };
      }
      return base.files[slot] && !prev.removed.includes(slot)
        ? { ...prev, removed: [...prev.removed, slot] }
        : prev;
    });
  };

  const onSave = async () => {
    setIsSaving(true);
    setSaveError(undefined);
    setServerErrors({});
    try {
      const saved = await saveBrandingSettings(
        buildBrandingFormData(values),
        base.resourceVersion || undefined,
      );
      onSaved(saved);
    } catch (e) {
      const error = e instanceof BrandingApiError ? e : new BrandingApiError(String(e));
      const { field, message } = parseBrandingServerError(error.message);
      setSaveError(error);
      setIsSaving(false);
      if (error.status === 400 && field) {
        setServerErrors({ [field]: message });
      }
      // The first field with an error, or the summary alert when the refusal names no field.
      setFocusField(BRANDING_FIELD_ORDER.find((f) => f === field) ?? 'total');
    }
  };

  const onConfirmReset = async () => {
    await resetBrandingSettings(base.resourceVersion || undefined);
    setIsResetOpen(false);
    onReset();
  };

  const renderFileField = (slot: BrandingSlot) => {
    const lightSlot = BRANDING_DARK_LOGO_FALLBACK[slot];
    return (
      <BrandingFileField
        slot={slot}
        url={urls[slot]}
        newFile={values.files[slot]}
        storedFile={base.files[slot]}
        isRemoved={values.removed.includes(slot)}
        error={errors[slot]}
        fallbackUrl={lightSlot && !errors[lightSlot] ? urls[lightSlot] : undefined}
        helperText={fileHelperText(slot)}
        isDisabled={isReadOnly || isSaving}
        onSelect={(file) => selectFile(slot, file)}
        onClear={() => clearFile(slot)}
      />
    );
  };

  const renderNameField = (
    field: 'productName' | 'portalName',
    label: string,
    helperText: string,
  ) => (
    <FormGroup label={label} fieldId={`branding-${field}`} isRequired={field === 'productName'}>
      <TextInput
        id={`branding-${field}`}
        data-testid={`branding-${field}`}
        value={values[field]}
        onChange={(_e, value) => setText(field, value)}
        isDisabled={isReadOnly || isSaving}
        validated={errors[field] ? 'error' : 'default'}
      />
      <FormHelperText>
        <HelperText>
          <HelperTextItem
            variant={errors[field] ? 'error' : 'default'}
            data-testid={errors[field] ? `branding-error-${field}` : `branding-helper-${field}`}
          >
            {errors[field] ?? helperText}
          </HelperTextItem>
        </HelperText>
      </FormHelperText>
    </FormGroup>
  );

  return (
    <Grid hasGutter>
      <GridItem md={7}>
        <Stack hasGutter>
          {isReadOnly ? (
            <StackItem>
              <Alert
                variant="info"
                isInline
                title="These branding settings are managed outside the dashboard."
                data-testid="branding-managed-externally"
              >
                The settings are read-only here. Change them where they are managed.
              </Alert>
            </StackItem>
          ) : null}
          <StackItem>
            <BrandingStatusAlert
              stored={stored}
              checkStopped={checkStopped}
              onRetryCheck={onRetryCheck}
            />
          </StackItem>
          {showResetNotice ? (
            <StackItem>
              <Alert
                variant="info"
                isInline
                isLiveRegion
                title={BRANDING_RESET_MESSAGE}
                data-testid="branding-reset-notice"
              />
            </StackItem>
          ) : null}
          {refreshFailed ? (
            <StackItem>
              <Alert
                variant="warning"
                isInline
                isLiveRegion
                title="Could not refresh the status; retrying."
                data-testid="branding-refresh-failed"
              />
            </StackItem>
          ) : null}
          {changedElsewhere ? (
            <StackItem>
              <Alert
                variant="warning"
                isInline
                title="The branding settings were changed elsewhere. Saving will fail until you reload the stored values."
                data-testid="branding-changed-elsewhere"
                actionLinks={
                  <AlertActionLink
                    onClick={onReload}
                    data-testid="branding-changed-elsewhere-reload"
                  >
                    Reload stored values
                  </AlertActionLink>
                }
              />
            </StackItem>
          ) : null}
          {stored.changedBy || stored.changedAt ? (
            <StackItem>
              <Content component="small" data-testid="branding-changed">
                Last saved on this page{stored.changedBy ? ` by ${stored.changedBy}` : ''}
                {stored.changedAt ? (
                  <>
                    {' '}
                    on <Timestamp date={new Date(stored.changedAt)} />
                  </>
                ) : null}
              </Content>
            </StackItem>
          ) : null}
          <StackItem>
            <Form
              onSubmit={(e) => {
                e.preventDefault();
              }}
            >
              <FormSection title="Dashboard">
                {renderNameField(
                  'productName',
                  'Product name',
                  `Used as the browser tab title, in the About dialog and as the logo's alternative text.${
                    PRODUCT_IDENTITY_NAME && !values.productName.trim()
                      ? ` Default: ${PRODUCT_IDENTITY_NAME}.`
                      : ''
                  }`,
                )}
                <FormGroup label="About text" fieldId="branding-aboutText">
                  <TextArea
                    id="branding-aboutText"
                    data-testid="branding-aboutText"
                    value={values.aboutText}
                    onChange={(_e, value) => setText('aboutText', value)}
                    isDisabled={isReadOnly || isSaving}
                    validated={errors.aboutText ? 'error' : 'default'}
                    resizeOrientation="vertical"
                  />
                  <FormHelperText>
                    <HelperText>
                      <HelperTextItem
                        variant={errors.aboutText ? 'error' : 'default'}
                        data-testid="branding-aboutText-helper"
                      >
                        {errors.aboutText ??
                          `Plain text. ${getAboutTextLength(
                            values.aboutText,
                          )} / ${BRANDING_ABOUT_MAX_LENGTH} characters`}
                      </HelperTextItem>
                    </HelperText>
                  </FormHelperText>
                </FormGroup>
                {renderFileField('logoLight')}
                {renderFileField('logoDark')}
                {renderFileField('favicon')}
              </FormSection>
              <FormSection title="MaaS portal">
                {renderNameField(
                  'portalName',
                  'Portal name',
                  'Optional. The portal uses the product name when this is empty.',
                )}
                {renderFileField('portalLogoLight')}
                {renderFileField('portalLogoDark')}
                {renderFileField('portalFavicon')}
              </FormSection>
              {errors.total ? (
                <Alert
                  variant="danger"
                  isInline
                  title={errors.total}
                  data-testid="branding-error-total"
                />
              ) : (
                <Content component="small">
                  Up to {BRANDING_SLOTS.length} files, each up to {BRANDING_FILE_MAX_BYTES / 1024}{' '}
                  KiB.
                </Content>
              )}
              {saveError ? (
                <Alert
                  variant="danger"
                  isInline
                  title={
                    saveError.status === 409
                      ? 'The branding settings could not be saved'
                      : 'Saving the branding settings failed'
                  }
                  id="branding-save-error"
                  data-testid="branding-save-error"
                  tabIndex={-1}
                  actionLinks={
                    saveError.status === 409 ? (
                      <AlertActionLink onClick={onReload} data-testid="branding-reload">
                        Reload stored values
                      </AlertActionLink>
                    ) : undefined
                  }
                >
                  {savedErrorMessage}
                </Alert>
              ) : null}
              {!isReadOnly ? (
                <ActionGroup>
                  <Button
                    variant="primary"
                    data-testid="branding-save"
                    onClick={onSave}
                    isLoading={isSaving}
                    isDisabled={
                      !isDirty || hasErrors || isSaving || !hasAnyBrandValue(values, base)
                    }
                  >
                    Save
                  </Button>
                  <Button
                    variant="secondary"
                    data-testid="branding-cancel"
                    onClick={() => {
                      setValues(getInitialFormValues(base));
                      setSaveError(undefined);
                      setServerErrors({});
                    }}
                    isDisabled={!isDirty || isSaving}
                  >
                    Cancel
                  </Button>
                  <Button
                    variant="link"
                    isDanger
                    data-testid="branding-reset"
                    onClick={() => setIsResetOpen(true)}
                    isDisabled={!hasStoredData(base) || isSaving}
                  >
                    Reset to default branding
                  </Button>
                </ActionGroup>
              ) : null}
              {!isReadOnly && !hasAnyBrandValue(values, base) ? (
                <FormHelperText>
                  <HelperText>
                    <HelperTextItem data-testid="branding-save-hint">
                      {hasStoredBrand(base)
                        ? 'A brand needs a product name or a file. To go back to the default brand, use Reset to default branding.'
                        : base.status.state === 'Invalid'
                        ? BRANDING_INVALID_HINT
                        : 'The default brand is in use. Enter a product name or choose a file to save a brand.'}
                    </HelperTextItem>
                  </HelperText>
                </FormHelperText>
              ) : null}
            </Form>
          </StackItem>
        </Stack>
      </GridItem>
      {isResetOpen ? (
        <ResetBrandingModal onConfirm={onConfirmReset} onClose={() => setIsResetOpen(false)} />
      ) : null}
    </Grid>
  );
};

export default BrandingSettingsForm;
