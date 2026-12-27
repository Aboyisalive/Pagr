// SPDX-License-Identifier: AGPL-3.0-only
/* English strings. Every user-facing string goes through t(). */
export const en = {
  app: {
    name: "PaGR",
    tagline: "Your study and research notebook",
  },
  auth: {
    signInTitle: "Sign in",
    signInSubtitle: "Welcome back to PaGR.",
    signUpTitle: "Create your account",
    signUpSubtitle: "Start your first notebook in minutes.",
    email: "Email",
    emailPlaceholder: "you@example.com",
    password: "Password",
    passwordPlaceholder: "Your password",
    passwordHint: "At least 8 characters.",
    displayName: "Display name",
    displayNamePlaceholder: "What should we call you?",
    displayNameOptional: "Display name (optional)",
    signIn: "Sign in",
    signUp: "Create account",
    signingIn: "Signing in…",
    signingUp: "Creating account…",
    noAccount: "New to PaGR?",
    createAccount: "Create an account",
    haveAccount: "Already have an account?",
    showPassword: "Show password",
    hidePassword: "Hide password",
    errors: {
      emailRequired: "Enter your email address.",
      emailInvalid: "Enter a valid email address.",
      passwordRequired: "Enter your password.",
      passwordTooShort: "Password must be at least 8 characters.",
      signInFailed:
        "We couldn't sign you in. Check your details and try again.",
      signUpFailed: "We couldn't create your account. Try again.",
      network: "We couldn't reach PaGR. Check your connection and try again.",
    },
  },
  home: {
    welcome: "Welcome, {{name}}",
    signedInAs: "Signed in as {{email}}",
    notebooksTitle: "Your notebooks",
    notebooksPlaceholder:
      "Notebook list arrives in the next step. Your account is ready.",
    signOut: "Sign out",
    signingOut: "Signing out…",
    signOutFailed: "Sign out failed. Try again.",
  },
  shell: {
    loading: "Loading PaGR…",
    loadFailed: "We couldn't load your account.",
    retry: "Try again",
    themeLight: "Switch to light theme",
    themeDark: "Switch to dark theme",
  },
} as const;
