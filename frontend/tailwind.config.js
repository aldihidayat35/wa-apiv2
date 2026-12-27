/** @type {import('tailwindcss').Config} */
export default {
  content: ['./index.html', './src/**/*.{js,ts,jsx,tsx}'],
  theme: {
    extend: {
      colors: {
        ink: '#10100F',
        paper: '#FFFBF2',
        'paper-muted': '#F7F1E3',
        mint: '#56EBC0',
        'mint-soft': '#A2F9DB',
        lemon: '#FFF367',
        'lemon-soft': '#FFFAB0',
        lilac: '#D9B7FA',
        'lilac-soft': '#EFE0FD',
        success: '#096343',
        'success-bg': '#D7F9E8',
        danger: '#AA2336',
        'danger-bg': '#FDE2E6',
        'warm-line': '#E3DAC5',
      },
      fontFamily: {
        sans: ['"Nunito Sans"', 'ui-rounded', 'system-ui', 'sans-serif'],
      },
      boxShadow: {
        pop: '3px 4px 0px #10100F',
        'pop-sm': '2px 2px 0px #10100F',
        'pop-lg': '5px 6px 0px #10100F',
      },
      borderRadius: {
        pop: '14px',
        'pop-sm': '10px',
      },
    },
  },
  plugins: [],
};
