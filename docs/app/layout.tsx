import type { Metadata, Viewport } from 'next';
import { headers } from 'next/headers';
import { Geist, Geist_Mono } from 'next/font/google';
import { RootProvider } from 'fumadocs-ui/provider/next';
import DocsSearchDialog from '@/components/search/search-dialog';
import {
  appDescription,
  appKeywords,
  appName,
  appTagline,
  organizationName,
  organizationUrl,
  siteUrl,
} from '@/lib/shared';
import './global.css';

const sans = Geist({ subsets: ['latin'], variable: '--font-geist-sans' });
const mono = Geist_Mono({ subsets: ['latin'], variable: '--font-geist-mono' });

export const metadata: Metadata = {
  metadataBase: new URL(siteUrl),
  applicationName: appName,
  title: { default: `${appName} — ${appTagline}`, template: `%s · ${appName}` },
  description: appDescription,
  keywords: appKeywords,
  authors: [{ name: organizationName, url: organizationUrl }],
  creator: organizationName,
  publisher: organizationName,
  alternates: {
    canonical: '/',
    types: {
      'text/plain': '/llms.txt',
      'text/markdown': '/llms-full.txt',
    },
  },
  openGraph: {
    siteName: appName,
    type: 'website',
    locale: 'en_US',
    url: '/',
    title: `${appName} — ${appTagline}`,
    description: appDescription,
    images: [
      {
        url: '/og/home/image.png',
        width: 1200,
        height: 630,
        alt: `${appName} — ${appTagline}`,
      },
    ],
  },
  twitter: {
    card: 'summary_large_image',
    title: `${appName} — ${appTagline}`,
    description: appDescription,
    images: ['/og/home/image.png'],
  },
  robots: {
    index: true,
    follow: true,
    googleBot: {
      index: true,
      follow: true,
      'max-image-preview': 'large',
      'max-snippet': -1,
      'max-video-preview': -1,
    },
  },
};

export const viewport: Viewport = {
  themeColor: [
    { media: '(prefers-color-scheme: light)', color: '#fcfcfe' },
    { media: '(prefers-color-scheme: dark)', color: '#0c0e16' },
  ],
};

export default async function Layout({ children }: LayoutProps<'/'>) {
  const nonce = (await headers()).get('x-nonce') ?? undefined;
  return (
    <html lang="en" className={`${sans.variable} ${mono.variable}`} suppressHydrationWarning>
      <body className="flex min-h-screen flex-col font-sans">
        <RootProvider theme={{ nonce }} search={{ SearchDialog: DocsSearchDialog }}>{children}</RootProvider>
      </body>
    </html>
  );
}
