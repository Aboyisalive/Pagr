// SPDX-License-Identifier: AGPL-3.0-only
import i18n from "i18next";
import { initReactI18next } from "react-i18next";

import { en } from "./en";

void i18n.use(initReactI18next).init({
  resources: { en: { translation: en } },
  lng: "en",
  fallbackLng: "en",
  interpolation: { escapeValue: false },
  react: { useSuspense: false },
});

export default i18n;
