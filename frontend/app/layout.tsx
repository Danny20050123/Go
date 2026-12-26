import type { Metadata } from "next";
import "./globals.css";

// Metadata describes the app independently from the interactive game UI.
export const metadata: Metadata = {
  title: "82-0",
  description: "NBA roster-building game",
};

// RootLayout supplies the shared document shell for every App Router page.
export default function RootLayout({ children }: LayoutProps<"/">) {
  return (
    <html lang="en">
      <body>{children}</body>
    </html>
  );
}
