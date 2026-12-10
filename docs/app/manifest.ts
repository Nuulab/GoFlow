import type { MetadataRoute } from 'next';
import { appDescription, appName } from '@/lib/shared';

export const revalidate = false;

export default function manifest(): MetadataRoute.Manifest {
  return {
    name: `${appName} Documentation`,
    short_name: appName,
    description: appDescription,
    start_url: '/',
    display: 'standalone',
    background_color: '#0c0e16',
    theme_color: '#0c0e16',
    icons: [
      {
        src: '/icon.png',
        sizes: '512x512',
        type: 'image/png',
      },
      {
        src: '/apple-icon.png',
        sizes: '180x180',
        type: 'image/png',
      },
    ],
  };
}
