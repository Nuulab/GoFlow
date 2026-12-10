import { generateOGImage } from 'fumadocs-ui/og';
import { appDescription, appName, appTagline } from '@/lib/shared';

export const revalidate = false;

export async function GET() {
  return generateOGImage({
    title: `${appName} — ${appTagline}`,
    description: appDescription,
    site: appName,
    primaryColor: 'rgba(91,141,238,0.35)',
    primaryTextColor: 'rgb(125,211,252)',
  });
}
