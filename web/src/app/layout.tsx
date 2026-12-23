import type { Metadata, Viewport } from "next";
import { Barlow, Barlow_Condensed } from "next/font/google";
import { LiveProvider } from "@/lib/live";
import { Toaster } from "@/components/Toast";
import { Shell } from "@/components/Shell";
import { themeScript } from "@/lib/theme-script";
import "./globals.css";

const text = Barlow({ subsets: ["latin"], weight: ["400", "500", "600"], variable: "--font-text" });
const num = Barlow_Condensed({ subsets: ["latin"], weight: ["500", "600"], variable: "--font-num" });

export const metadata: Metadata = { title: "MiniClimate", description: "Room climate control" };
export const viewport: Viewport = {
  themeColor: [
    { media: "(prefers-color-scheme: light)", color: "#EDF1F2" },
    { media: "(prefers-color-scheme: dark)", color: "#0F1619" },
  ],
  width: "device-width",
  initialScale: 1,
};

export default function RootLayout({ children }: { children: React.ReactNode }) {
  return (
    <html lang="en" className={`${text.variable} ${num.variable}`} suppressHydrationWarning>
      <head>
        <script dangerouslySetInnerHTML={{ __html: themeScript }} />
      </head>
      <body>
        <LiveProvider>
          <Toaster>
            <Shell>{children}</Shell>
          </Toaster>
        </LiveProvider>
      </body>
    </html>
  );
}
