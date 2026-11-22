import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, test, vi } from 'vitest'
import { LoginForm } from '@/components/login-form'

test('shows inline errors and does not submit empty form', async () => {
  const onSubmit = vi.fn()
  render(<LoginForm onSubmit={onSubmit} />)
  await userEvent.click(screen.getByRole('button', { name: 'Sign in' }))
  expect(await screen.findByText('Username is required')).toBeInTheDocument()
  expect(await screen.findByText('Password is required')).toBeInTheDocument()
  expect(onSubmit).not.toHaveBeenCalled()
})

test('submits values when valid', async () => {
  const onSubmit = vi.fn()
  render(<LoginForm onSubmit={onSubmit} />)
  await userEvent.type(screen.getByLabelText('Username'), 'alice')
  await userEvent.type(screen.getByLabelText('Password'), 'secret')
  await userEvent.click(screen.getByRole('button', { name: 'Sign in' }))
  await waitFor(() =>
    expect(onSubmit).toHaveBeenCalledWith({ username: 'alice', password: 'secret' }),
  )
})

test('renders server error', () => {
  render(<LoginForm onSubmit={vi.fn()} error="Too many attempts, try again in a minute" />)
  expect(screen.getByText(/Too many attempts/)).toBeInTheDocument()
})
