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
import FormSection from '#~/components/pf-overrides/FormSection';
import {
  BrandingApiError,
  resetBrandingSettings,
  saveBrandingSettings,
} from '#~/services/brandingSettingsService';
import {
  BRANDING_ABOUT_MAX_LENGTH,
  BRANDING_FILE_MAX_BYTES,
  BRANDING_PENDING_MESSAGE,
  BRANDING_SLOT_INFO,
  BRANDING_TOTAL_MAX_BYTES,
} from './const';
import { BrandingFormValues, BrandingSettings, BrandingSlot } from './types';
import {
  buildBrandingFormData,
  getAboutTextLength,
  getInitialFormValues,
  hasAnyBrandValue,
  isBrandingFormDirty,
  validateBrandingForm,
} from './utils';
import useBrandingImageUrls from './hooks/useBrandingImageUrls';
import BrandingFileField from './BrandingFileField';
import BrandingPreview from './BrandingPreview';
import ResetBrandingModal from './ResetBrandingModal';

type BrandingSettingsFormProps = {
  /** The latest stored settings from the last successful GET. */
  stored: BrandingSettings;
  /** The last refresh failed; the form keeps the previous values while polling retries. */
  refreshFailed: boolean;
  onSaved: (settings: BrandingSettings) => void;
  onReload: () => void;
};

const fileHelperText = (slot: BrandingSlot): string =>
  `${BRANDING_SLOT_INFO[slot].extensions.map((e) => e.toUpperCase()).join(', ')}, up to ${
    BRANDING_FILE_MAX_BYTES / 1024
  } KiB.`;

const BrandingStatusAlert: React.FC<{ stored: BrandingSettings }> = ({ stored }) => {
  switch (stored.status.state) {
    case 'Pending':
      return (
        <Alert
          variant="info"
          isInline
          title={BRANDING_PENDING_MESSAGE}
          data-testid="branding-status-pending"
        />
      );
    case 'Applied':
      return (
        <Alert
          variant="success"
          isInline
          title="The brand is applied."
          data-testid="branding-status-applied"
        />
      );
    case 'Invalid':
      return (
        <Alert
          variant="danger"
          isInline
          title="The dashboard could not apply this brand."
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
  onSaved,
  onReload,
}) => {
  // The stored values the edits are based on; `stored` may move ahead when another admin saves.
  const [base, setBase] = React.useState(stored);
  const [values, setValues] = React.useState<BrandingFormValues>(() =>
    getInitialFormValues(stored),
  );
  const [isSaving, setIsSaving] = React.useState(false);
  const [saveError, setSaveError] = React.useState<BrandingApiError>();
  const [isResetOpen, setIsResetOpen] = React.useState(false);

  const isReadOnly = stored.managedExternally;
  const errors = React.useMemo(() => validateBrandingForm(values, base), [values, base]);
  const hasErrors = Object.keys(errors).length > 0;
  const isDirty = isBrandingFormDirty(values, base);
  const changedElsewhere = stored.resourceVersion !== base.resourceVersion;
  if (changedElsewhere && !isDirty && !isSaving) {
    // No edits to keep: show the new stored values, as a remount would.
    setBase(stored);
    setValues(getInitialFormValues(stored));
  }
  const urls = useBrandingImageUrls(values.files, values.removed, base);

  const setText = (field: 'productName' | 'portalName' | 'aboutText', value: string) =>
    setValues((prev) => ({ ...prev, [field]: value }));

  const selectFile = (slot: BrandingSlot, file: File) =>
    setValues((prev) => ({
      ...prev,
      files: { ...prev.files, [slot]: file },
      removed: prev.removed.filter((s) => s !== slot),
    }));

  const clearFile = (slot: BrandingSlot) =>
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

  const onSave = async () => {
    setIsSaving(true);
    setSaveError(undefined);
    try {
      const saved = await saveBrandingSettings(
        buildBrandingFormData(values),
        base.resourceVersion || undefined,
      );
      onSaved(saved);
    } catch (e) {
      setSaveError(e instanceof BrandingApiError ? e : new BrandingApiError(String(e)));
      setIsSaving(false);
    }
  };

  const onConfirmReset = async () => {
    await resetBrandingSettings(base.resourceVersion || undefined);
    setIsResetOpen(false);
    onReload();
  };

  const renderFileField = (slot: BrandingSlot) => (
    <BrandingFileField
      slot={slot}
      url={urls[slot]}
      newFile={values.files[slot]}
      storedFile={base.files[slot]}
      isRemoved={values.removed.includes(slot)}
      error={errors[slot]}
      helperText={fileHelperText(slot)}
      isDisabled={isReadOnly || isSaving}
      onSelect={(file) => selectFile(slot, file)}
      onClear={() => clearFile(slot)}
    />
  );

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
            data-testid={errors[field] ? `branding-error-${field}` : undefined}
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
            <BrandingStatusAlert stored={stored} />
          </StackItem>
          {refreshFailed ? (
            <StackItem>
              <Alert
                variant="warning"
                isInline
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
                Last changed{stored.changedBy ? ` by ${stored.changedBy}` : ''}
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
                  'Shown in the masthead, the browser tab title and the About dialog.',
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
                  All files together can be up to {BRANDING_TOTAL_MAX_BYTES / 1024} KiB.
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
                  data-testid="branding-save-error"
                  actionLinks={
                    saveError.status === 409 ? (
                      <AlertActionLink onClick={onReload} data-testid="branding-reload">
                        Reload stored values
                      </AlertActionLink>
                    ) : undefined
                  }
                >
                  {saveError.message}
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
                    isDisabled={!base.resourceVersion || isSaving}
                  >
                    Reset to default branding
                  </Button>
                </ActionGroup>
              ) : null}
            </Form>
          </StackItem>
        </Stack>
      </GridItem>
      <GridItem md={5}>
        <BrandingPreview
          productName={values.productName}
          portalName={values.portalName}
          aboutText={values.aboutText}
          urls={urls}
        />
      </GridItem>
      {isResetOpen ? (
        <ResetBrandingModal onConfirm={onConfirmReset} onClose={() => setIsResetOpen(false)} />
      ) : null}
    </Grid>
  );
};

export default BrandingSettingsForm;
