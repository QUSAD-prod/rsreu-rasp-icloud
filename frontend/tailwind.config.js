export default {
  content: ['./index.html', './src/**/*.{js,jsx}'],
  theme: {
    extend: {
      fontFamily: { sans: ['Geist Variable', 'system-ui', '-apple-system', 'Segoe UI', 'sans-serif'] },
      colors: {
        accent: { DEFAULT: 'var(--accent)', soft: 'var(--accent-alt)' },
      },
    },
  },
  plugins: [],
}
