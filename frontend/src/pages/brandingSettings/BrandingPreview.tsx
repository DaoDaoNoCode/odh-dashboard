import * as React from 'react';
import {
  Card,
  CardBody,
  CardTitle,
  Content,
  Flex,
  FlexItem,
  Stack,
  StackItem,
  Title,
} from '@patternfly/react-core';
import { BrandingImageUrls } from './hooks/useBrandingImageUrls';
import BrandingImage from './BrandingImage';
import './BrandingPreview.scss';

/** Fixed light or dark masthead backing from BrandingPreview.scss, independent of the page theme. */
export const getBrandingBackingClassName = (theme: 'light' | 'dark'): string =>
  `odh-branding-preview__masthead${theme === 'dark' ? ' m-dark' : ''}`;

type MastheadMockProps = {
  name: string;
  logoUrl?: string;
  theme: 'light' | 'dark';
  testId: string;
};

const MastheadMock: React.FC<MastheadMockProps> = ({ name, logoUrl, theme, testId }) => (
  <Card isCompact className={getBrandingBackingClassName(theme)} data-testid={testId}>
    <CardBody>
      <Flex alignItems={{ default: 'alignItemsCenter' }}>
        <FlexItem>
          {logoUrl ? (
            <BrandingImage src={logoUrl} alt={`${name} logo, ${theme} theme`} />
          ) : (
            <span>Default logo</span>
          )}
        </FlexItem>
      </Flex>
    </CardBody>
  </Card>
);

type BrandingPreviewProps = {
  productName: string;
  portalName: string;
  aboutText: string;
  urls: BrandingImageUrls;
};

/** In-browser mockup of how branding will appear once changes are saved. */
const BrandingPreview: React.FC<BrandingPreviewProps> = ({
  productName,
  portalName,
  aboutText,
  urls,
}) => {
  const name = productName.trim() || 'Default product name';
  const portal = portalName.trim() || name;
  const aboutLines = aboutText.replace(/\r\n/g, '\n').split('\n');

  return (
    <Stack hasGutter data-testid="branding-preview">
      <StackItem>
        <Title headingLevel="h3" size="md">
          Masthead
        </Title>
      </StackItem>
      <StackItem>
        <MastheadMock
          name={name}
          logoUrl={urls.logoLight}
          theme="light"
          testId="branding-preview-masthead-light"
        />
      </StackItem>
      <StackItem>
        <MastheadMock
          name={name}
          logoUrl={urls.logoDark ?? urls.logoLight}
          theme="dark"
          testId="branding-preview-masthead-dark"
        />
      </StackItem>
      <StackItem>
        <Title headingLevel="h3" size="md">
          Browser tab
        </Title>
      </StackItem>
      <StackItem>
        <Card isCompact data-testid="branding-preview-tab">
          <CardBody>
            <Flex
              alignItems={{ default: 'alignItemsCenter' }}
              spaceItems={{ default: 'spaceItemsSm' }}
            >
              {urls.favicon ? (
                <FlexItem>
                  <BrandingImage src={urls.favicon} alt="Tab icon" variant="icon" />
                </FlexItem>
              ) : null}
              <FlexItem data-testid="branding-preview-tab-title">{name}</FlexItem>
            </Flex>
          </CardBody>
        </Card>
      </StackItem>
      <StackItem>
        <Title headingLevel="h3" size="md">
          About dialog
        </Title>
      </StackItem>
      <StackItem>
        <Card className={getBrandingBackingClassName('light')} data-testid="branding-preview-about">
          <CardTitle>
            <Stack hasGutter>
              {urls.logoLight ? (
                <StackItem>
                  <BrandingImage src={urls.logoLight} alt={`${name} logo`} />
                </StackItem>
              ) : null}
              <StackItem>
                <Title headingLevel="h4" data-testid="branding-preview-about-name">
                  {name}
                </Title>
              </StackItem>
            </Stack>
          </CardTitle>
          {aboutText.trim() ? (
            <CardBody>
              <Content component="p" data-testid="branding-preview-about-text">
                {aboutLines.map((line, i) => (
                  <React.Fragment key={i}>
                    {i > 0 ? <br /> : null}
                    {line}
                  </React.Fragment>
                ))}
              </Content>
            </CardBody>
          ) : null}
        </Card>
      </StackItem>
      <StackItem>
        <Title headingLevel="h3" size="md">
          MaaS portal masthead
        </Title>
      </StackItem>
      <StackItem>
        <MastheadMock
          name={portal}
          logoUrl={urls.portalLogoLight}
          theme="light"
          testId="branding-preview-portal-light"
        />
      </StackItem>
      <StackItem>
        <MastheadMock
          name={portal}
          logoUrl={urls.portalLogoDark ?? urls.portalLogoLight}
          theme="dark"
          testId="branding-preview-portal-dark"
        />
      </StackItem>
    </Stack>
  );
};

export default BrandingPreview;
